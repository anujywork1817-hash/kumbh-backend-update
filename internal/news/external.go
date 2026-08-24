package news

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/kumbh/capsule-booking/internal/config"
)

// externalQuery is what the app's news tab is actually about — a general
// "top headlines" feed would be mostly irrelevant to Kumbh Stays guests.
const externalQuery = "Kumbh Mela"

// cacheTTL keeps both providers' free tiers (100 req/day) from being burned
// by every guest opening the News tab; the feed is not time-critical enough
// to need a fresh fetch on every request.
const cacheTTL = 15 * time.Minute

var (
	cacheMu      sync.Mutex
	cachedItems  []News
	cachedAt     time.Time
	cachedSource string // which provider served the cache, for logging only
)

// GetExternalNews returns cached results if fresh, otherwise tries
// NewsAPI.org first and falls back to GNews.io on any failure (missing key,
// network error, rate limit, bad response). Returns (nil, nil) rather than
// an error when neither provider is configured or both fail — external news
// is a best-effort addition to the feed, never a reason to fail the request.
func GetExternalNews() []News {
	cacheMu.Lock()
	if !cachedAt.IsZero() && time.Since(cachedAt) < cacheTTL {
		items := cachedItems
		cacheMu.Unlock()
		return items
	}
	cacheMu.Unlock()

	items, source, err := fetchFromNewsAPI()
	if err != nil || len(items) == 0 {
		items, source, err = fetchFromGNews()
	}
	if err != nil {
		fmt.Printf("news: both providers failed, serving stale/empty cache: %v\n", err)
		cacheMu.Lock()
		stale := cachedItems
		cacheMu.Unlock()
		return stale
	}

	cacheMu.Lock()
	cachedItems = items
	cachedAt = time.Now()
	cachedSource = source
	cacheMu.Unlock()

	return items
}

func httpGetJSON(rawURL string, target interface{}) error {
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Get(rawURL)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("status %d: %s", resp.StatusCode, string(body))
	}
	return json.Unmarshal(body, target)
}

// ── NewsAPI.org ──────────────────────────────────────────────────────────

type newsAPIResponse struct {
	Status   string `json:"status"`
	Articles []struct {
		Source struct {
			Name string `json:"name"`
		} `json:"source"`
		Title       string `json:"title"`
		Description string `json:"description"`
		URL         string `json:"url"`
		URLToImage  string `json:"urlToImage"`
		PublishedAt string `json:"publishedAt"`
	} `json:"articles"`
}

func fetchFromNewsAPI() ([]News, string, error) {
	key := config.App.NewsAPIKey
	if key == "" {
		return nil, "", fmt.Errorf("NEWSAPI_KEY not configured")
	}

	endpoint := "https://newsapi.org/v2/everything?" + url.Values{
		"q":        {externalQuery},
		"language": {"en"},
		"sortBy":   {"publishedAt"},
		"pageSize": {"20"},
		"apiKey":   {key},
	}.Encode()

	var res newsAPIResponse
	if err := httpGetJSON(endpoint, &res); err != nil {
		return nil, "", fmt.Errorf("newsapi: %w", err)
	}
	if res.Status != "ok" {
		return nil, "", fmt.Errorf("newsapi: status %q", res.Status)
	}

	items := make([]News, 0, len(res.Articles))
	for _, a := range res.Articles {
		if a.Title == "" || a.URL == "" {
			continue
		}
		items = append(items, toExternalNews(a.Title, a.Description, a.URL,
			a.URLToImage, a.Source.Name, a.PublishedAt))
	}
	return items, "newsapi", nil
}

// ── GNews.io ─────────────────────────────────────────────────────────────

type gnewsResponse struct {
	Articles []struct {
		Title       string `json:"title"`
		Description string `json:"description"`
		URL         string `json:"url"`
		Image       string `json:"image"`
		PublishedAt string `json:"publishedAt"`
		Source      struct {
			Name string `json:"name"`
		} `json:"source"`
	} `json:"articles"`
}

func fetchFromGNews() ([]News, string, error) {
	key := config.App.GNewsKey
	if key == "" {
		return nil, "", fmt.Errorf("GNEWS_KEY not configured")
	}

	endpoint := "https://gnews.io/api/v4/search?" + url.Values{
		"q":      {externalQuery},
		"lang":   {"en"},
		"max":    {"20"},
		"apikey": {key},
	}.Encode()

	var res gnewsResponse
	if err := httpGetJSON(endpoint, &res); err != nil {
		return nil, "", fmt.Errorf("gnews: %w", err)
	}

	items := make([]News, 0, len(res.Articles))
	for _, a := range res.Articles {
		if a.Title == "" || a.URL == "" {
			continue
		}
		items = append(items, toExternalNews(a.Title, a.Description, a.URL,
			a.Image, a.Source.Name, a.PublishedAt))
	}
	return items, "gnews", nil
}

// toExternalNews normalizes either provider's article into the same News
// shape the app already renders for admin-posted announcements. The id is
// derived from the article URL (stable across requests, no DB row needed);
// SourceURL/SourceName tell the app to render this as "read more" content
// rather than a full in-app post.
func toExternalNews(title, description, articleURL, imageURL, sourceName, publishedAt string) News {
	published, err := time.Parse(time.RFC3339, publishedAt)
	if err != nil {
		published = time.Now()
	}

	var img *string
	if imageURL != "" {
		img = &imageURL
	}
	var src *string
	if sourceName != "" {
		src = &sourceName
	}
	articleURLCopy := articleURL

	return News{
		ID:          "ext-" + articleURL,
		Title:       title,
		Body:        description,
		ImageURL:    img,
		IsPublished: true,
		CreatedAt:   published,
		UpdatedAt:   published,
		IsExternal:  true,
		SourceName:  src,
		SourceURL:   &articleURLCopy,
	}
}
