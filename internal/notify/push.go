package notify

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"

	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/oauth2/google"
)

// Sends push notifications via the FCM HTTP v1 API directly — a JWT-signed
// service-account token plus a plain POST — instead of the full Firebase
// Admin SDK. That SDK bundles Firestore, Cloud Monitoring, gRPC,
// OpenTelemetry and more just to reach the one Messaging endpoint this app
// needs, which made a from-scratch build pull in a dependency tree heavy
// enough to blow through the available disk space compiling it.
// golang.org/x/oauth2/google is the only extra dependency this needs, and
// it's already a near-universal transitive dependency of anything touching
// Google APIs.

var (
	fcmProjectID string
	fcmCreds     *google.Credentials
	fcmReady     bool
	fcmInitOnce  sync.Once
)

// fcmEnsureInit lazily loads the service-account key into an OAuth2
// credential scoped for FCM. Every push becomes a silent no-op (not an
// error) until it's configured.
//
// Reads FIREBASE_SERVICE_ACCOUNT_JSON_B64 (the key file's raw bytes,
// base64-encoded) in preference to FIREBASE_SERVICE_ACCOUNT_JSON (the plain
// JSON text). The private_key field inside that JSON is itself a PEM block
// containing literal "\n" escapes — passing that through a shell variable,
// a CLI's own JSON option-settings parsing, and however EB stores env vars
// is exactly the kind of path that quietly mangles embedded newlines (this
// is what actually happened the first time — the deployed key failed to
// parse as PEM). Base64 has no characters any of those layers treat
// specially, so it survives the trip intact; the code below just decodes it
// before doing anything else. The plain-JSON var is kept as a fallback for
// anyone who sets it directly in a `.env` file, where this risk doesn't
// apply.
func fcmEnsureInit() {
	fcmInitOnce.Do(func() {
		raw := loadServiceAccountJSON()
		if raw == "" {
			return
		}

		var parsed struct {
			ProjectID string `json:"project_id"`
		}
		if err := json.Unmarshal([]byte(raw), &parsed); err != nil || parsed.ProjectID == "" {
			fmt.Printf("Firebase service account is not valid JSON: %v\n", err)
			return
		}

		creds, err := google.CredentialsFromJSON(context.Background(), []byte(raw),
			"https://www.googleapis.com/auth/firebase.messaging")
		if err != nil {
			fmt.Printf("Failed to load Firebase credentials: %v\n", err)
			return
		}

		fcmProjectID = parsed.ProjectID
		fcmCreds = creds
		fcmReady = true
	})
}

func loadServiceAccountJSON() string {
	if b64 := os.Getenv("FIREBASE_SERVICE_ACCOUNT_JSON_B64"); b64 != "" {
		decoded, err := base64.StdEncoding.DecodeString(b64)
		if err != nil {
			fmt.Printf("FIREBASE_SERVICE_ACCOUNT_JSON_B64 is not valid base64: %v\n", err)
			return ""
		}
		return string(decoded)
	}
	return os.Getenv("FIREBASE_SERVICE_ACCOUNT_JSON")
}

// PushConfigured reports whether FCM is actually wired up, for callers that
// want to skip work (like fetching a big user list for a broadcast) they'd
// otherwise do for nothing.
func PushConfigured() bool {
	fcmEnsureInit()
	return fcmReady
}

type fcmMessage struct {
	Message struct {
		Token        string            `json:"token"`
		Notification map[string]string `json:"notification"`
		Data         map[string]string `json:"data,omitempty"`
	} `json:"message"`
}

// pushToUser sends an FCM push to every device this user is registered on.
// A token FCM reports as no-longer-registered (uninstalled app, or a stale
// token from before a reinstall) is pruned so it isn't retried forever.
func pushToUser(db *pgxpool.Pool, userID, title, body, notifType string) {
	fcmEnsureInit()
	if !fcmReady {
		return
	}

	rows, err := db.Query(context.Background(),
		`SELECT fcm_token FROM device_tokens WHERE user_id = $1`, userID)
	if err != nil {
		return
	}
	var tokens []string
	for rows.Next() {
		var t string
		if rows.Scan(&t) == nil {
			tokens = append(tokens, t)
		}
	}
	rows.Close()
	if len(tokens) == 0 {
		return
	}

	tok, err := fcmCreds.TokenSource.Token()
	if err != nil {
		fmt.Printf("FCM token fetch failed: %v\n", err)
		return
	}

	url := fmt.Sprintf("https://fcm.googleapis.com/v1/projects/%s/messages:send", fcmProjectID)
	for _, token := range tokens {
		var msg fcmMessage
		msg.Message.Token = token
		msg.Message.Notification = map[string]string{"title": title, "body": body}
		msg.Message.Data = map[string]string{"type": notifType}

		payload, _ := json.Marshal(msg)
		req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(payload))
		if err != nil {
			continue
		}
		req.Header.Set("Authorization", "Bearer "+tok.AccessToken)
		req.Header.Set("Content-Type", "application/json")

		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			fmt.Printf("FCM send failed for user %s: %v\n", userID, err)
			continue
		}
		respBody, _ := io.ReadAll(resp.Body)
		resp.Body.Close()

		if resp.StatusCode == http.StatusOK {
			continue
		}
		// UNREGISTERED is FCM's documented error status for a token that no
		// longer exists (uninstall, or superseded by a reinstall) — the
		// only case worth actively pruning rather than just logging.
		if strings.Contains(string(respBody), "UNREGISTERED") {
			db.Exec(context.Background(),
				`DELETE FROM device_tokens WHERE fcm_token = $1`, token)
		} else {
			fmt.Printf("FCM send failed for user %s: %d %s\n", userID, resp.StatusCode, respBody)
		}
	}
}
