// Package whatsapp sends guest notifications via the Meta WhatsApp Cloud
// API. It is entirely best-effort: every send happens in a background
// goroutine from the caller, and every failure is logged, never returned to
// the guest-facing request — a missing/invalid token or an unreachable Graph
// API must never break booking confirmation or payment verification.
package whatsapp

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"regexp"
	"time"
)

// graphAPIVersion is pinned rather than "latest" so Meta deprecating a
// version doesn't silently change behavior underneath us.
const graphAPIVersion = "v21.0"

// Client talks to one WhatsApp Business phone number via the Cloud API.
type Client struct {
	PhoneNumberID string // e.g. "123456789012345" — NOT the phone number itself
	AccessToken   string
	httpClient    *http.Client
}

func NewClient(phoneNumberID, accessToken string) *Client {
	if phoneNumberID == "" || accessToken == "" {
		return nil
	}
	return &Client{
		PhoneNumberID: phoneNumberID,
		AccessToken:   accessToken,
		httpClient:    &http.Client{Timeout: 15 * time.Second},
	}
}

func (c *Client) endpoint(suffix string) string {
	return fmt.Sprintf("https://graph.facebook.com/%s/%s/%s", graphAPIVersion, c.PhoneNumberID, suffix)
}

func (c *Client) post(url string, body interface{}) ([]byte, error) {
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.AccessToken)
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	respBody, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("whatsapp API %d: %s", resp.StatusCode, string(respBody))
	}
	return respBody, nil
}

// SendText sends a free-form text message. Per WhatsApp policy this only
// succeeds if the recipient messaged this business number within the last
// 24 hours, OR the message uses an approved template (see SendTemplate).
// New/test numbers on the free tier have no approved templates yet, so
// SendBookingConfirmation below tries text first and that's expected to be
// the working path once a guest has said anything to the business number.
func (c *Client) SendText(toE164, body string) error {
	_, err := c.post(c.endpoint("messages"), map[string]interface{}{
		"messaging_product": "whatsapp",
		"to":                toE164,
		"type":              "text",
		"text":              map[string]string{"body": body},
	})
	return err
}

// SendImage sends an image by URL with a caption. The URL must be reachable
// by Meta's servers — a localhost/LAN address will fail, which is why
// SendBookingConfirmation only attempts this when a public base URL is
// configured (APP_PUBLIC_URL).
func (c *Client) SendImage(toE164, imageURL, caption string) error {
	_, err := c.post(c.endpoint("messages"), map[string]interface{}{
		"messaging_product": "whatsapp",
		"to":                toE164,
		"type":              "image",
		"image": map[string]string{
			"link":    imageURL,
			"caption": caption,
		},
	})
	return err
}

// SendTemplate sends a pre-approved message template — the only way to
// message a guest proactively (i.e. before they've written to the business
// number) once outside the 24-hour session window. templateName must exist
// and be approved in Meta Business Manager; langCode is a locale like
// "en_US". Unused until a template is approved, but wired up so switching
// over later is a one-line change in SendBookingConfirmation.
func (c *Client) SendTemplate(toE164, templateName, langCode string, bodyParams []string) error {
	params := make([]map[string]string, len(bodyParams))
	for i, p := range bodyParams {
		params[i] = map[string]string{"type": "text", "text": p}
	}
	_, err := c.post(c.endpoint("messages"), map[string]interface{}{
		"messaging_product": "whatsapp",
		"to":                toE164,
		"type":              "template",
		"template": map[string]interface{}{
			"name":     templateName,
			"language": map[string]string{"code": langCode},
			"components": []map[string]interface{}{
				{"type": "body", "parameters": params},
			},
		},
	})
	return err
}

// UploadMedia pushes image bytes directly to Meta's servers and returns a
// media ID usable in SendImageByID. This is the path that works without a
// public HTTPS URL for this server — SendImage (by link) would otherwise
// require Meta's servers to reach back into our LAN, which they can't.
func (c *Client) UploadMedia(pngBytes []byte, filename string) (string, error) {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)

	if err := w.WriteField("messaging_product", "whatsapp"); err != nil {
		return "", err
	}
	if err := w.WriteField("type", "image/png"); err != nil {
		return "", err
	}
	part, err := w.CreateFormFile("file", filename)
	if err != nil {
		return "", err
	}
	if _, err := part.Write(pngBytes); err != nil {
		return "", err
	}
	if err := w.Close(); err != nil {
		return "", err
	}

	req, err := http.NewRequest(http.MethodPost, c.endpoint("media"), &buf)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+c.AccessToken)
	req.Header.Set("Content-Type", w.FormDataContentType())

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	respBody, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 300 {
		return "", fmt.Errorf("whatsapp media upload %d: %s", resp.StatusCode, string(respBody))
	}

	var out struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(respBody, &out); err != nil {
		return "", fmt.Errorf("whatsapp media upload: unexpected response %s", string(respBody))
	}
	if out.ID == "" {
		return "", fmt.Errorf("whatsapp media upload: no id in response %s", string(respBody))
	}
	return out.ID, nil
}

// SendImageByID sends a previously-uploaded image (see UploadMedia).
func (c *Client) SendImageByID(toE164, mediaID, caption string) error {
	_, err := c.post(c.endpoint("messages"), map[string]interface{}{
		"messaging_product": "whatsapp",
		"to":                toE164,
		"type":              "image",
		"image": map[string]string{
			"id":      mediaID,
			"caption": caption,
		},
	})
	return err
}

var nonDigits = regexp.MustCompile(`\D`)

// NormalizeIndianNumber turns whatever a guest typed into the E.164 digits
// WhatsApp's API expects (country code + number, no "+", no spaces). Bare
// 10-digit numbers are assumed Indian (91) since that's this app's guest
// base; anything already carrying a country code (11+ digits) is passed
// through as-is. Returns ok=false for anything too short to be a real
// mobile number, so callers can skip sending instead of hitting the API
// with garbage test data.
func NormalizeIndianNumber(raw string) (e164 string, ok bool) {
	digits := nonDigits.ReplaceAllString(raw, "")
	switch {
	case len(digits) == 10:
		return "91" + digits, true
	case len(digits) >= 11 && len(digits) <= 15:
		return digits, true
	default:
		return "", false
	}
}
