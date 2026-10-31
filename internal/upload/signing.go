package upload

import (
	"context"
	"time"
)

// passportURLTTL is how long a passport-photo URL stays valid after it's
// handed to a client. Short-lived on purpose — these are ID documents; a
// link that leaked (browser history, a screenshot, a shared support
// ticket) shouldn't stay a working door into someone's passport photo
// indefinitely.
const passportURLTTL = 15 * time.Minute

// SignedPassportURL turns whatever's stored in a user's passport_url column
// into a URL a client can actually load right now.
//
//   - New rows (uploaded after the S3 migration) store an S3 object key like
//     "passports/<filename>" — this mints a fresh S3 presigned GET URL for
//     it, valid for passportURLTTL.
//   - Old rows (uploaded before the migration, when files lived on the EB
//     instance's local disk) point at files that no longer exist — local
//     disk doesn't survive a redeploy on Elastic Beanstalk's Go platform.
//     Those guests need to re-upload; this returns "" rather than a URL
//     that would just 404, so the app can show "please re-upload" instead
//     of a broken image.
func SignedPassportURL(rawPath string) string {
	if u, ok := localPassportURL(rawPath); ok {
		return u
	}
	if rawPath == "" || !isS3Key(rawPath) {
		return ""
	}
	url, err := presignedPassportURL(context.Background(), rawPath)
	if err != nil {
		return ""
	}
	return url
}
