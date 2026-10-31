package upload

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
)

func localPassportMode() bool { return os.Getenv("PASSPORT_STORAGE") == "local" }

func localSign(name string, exp int64) string {
	m := hmac.New(sha256.New, []byte(os.Getenv("JWT_SECRET")))
	m.Write([]byte(name + "|" + strconv.FormatInt(exp, 10)))
	return hex.EncodeToString(m.Sum(nil))
}

// storePassport saves to ./uploads/passports when PASSPORT_STORAGE=local,
// otherwise uses the normal S3 upload.
func storePassport(ctx context.Context, filename string, r io.Reader, contentType string) (string, error) {
	if !localPassportMode() {
		return putPassportObject(ctx, filename, r, contentType)
	}
	dir := filepath.Join("uploads", "passports")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	f, err := os.Create(filepath.Join(dir, filename))
	if err != nil {
		return "", err
	}
	defer f.Close()
	if _, err := io.Copy(f, r); err != nil {
		return "", err
	}
	return "/uploads/passports/" + filename, nil
}

// localPassportURL turns a stored local path into a 15-minute signed link.
func localPassportURL(raw string) (string, bool) {
	if !localPassportMode() || !strings.HasPrefix(raw, "/uploads/passports/") {
		return "", false
	}
	name := filepath.Base(raw)
	exp := time.Now().Add(15 * time.Minute).Unix()
	return fmt.Sprintf("/passport-files/%s?exp=%d&sig=%s", name, exp, localSign(name, exp)), true
}

// ServeLocalPassport serves a passport only with a valid, unexpired signature.
func ServeLocalPassport(c *gin.Context) {
	if !localPassportMode() {
		c.Status(http.StatusNotFound)
		return
	}
	name := filepath.Base(c.Param("name"))
	exp, err := strconv.ParseInt(c.Query("exp"), 10, 64)
	if err != nil || time.Now().Unix() > exp ||
		!hmac.Equal([]byte(c.Query("sig")), []byte(localSign(name, exp))) {
		c.Status(http.StatusForbidden)
		return
	}
	c.File(filepath.Join("uploads", "passports", name))
}
