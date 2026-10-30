package upload

import (
	"context"
	"io"
	"log"
	"os"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

// passportBucket holds passport/ID photos. Deliberately a *separate* bucket
// from anything the app serves publicly (tent photos, etc.) so a bucket
// policy mistake elsewhere can never accidentally expose these — this
// bucket has Block Public Access on and no bucket policy granting public
// read at all; the ONLY way in is a presigned URL minted by this package.
//
// This replaces local disk (uploads/passports/) entirely. Local disk on
// Elastic Beanstalk's Go platform doesn't survive a redeploy — the app
// directory is recreated from the source bundle every time — so every
// previously uploaded passport photo was silently lost on the next deploy.
// S3 is the actual fix the original architecture review called for
// ("private object storage and short-lived signed URLs"), not just a
// workaround for the redeploy issue.
var passportBucket = envOr("PASSPORT_S3_BUCKET", "kumbh-passports-prod")

// passportBucketRegion pins the S3 client to the bucket's actual region.
// aws-sdk-go-v2's LoadDefaultConfig doesn't reliably discover a region on
// its own on Elastic Beanstalk (no AWS_REGION env var set, and it doesn't
// fall back to the EC2 instance-metadata region unless explicitly told to)
// — without this it fails every S3 call with "MissingRegion".
var passportBucketRegion = envOr("PASSPORT_S3_REGION", "ap-south-1")

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

var s3Client *s3.Client

// s3() lazily builds the client from the standard AWS credential chain —
// on Elastic Beanstalk that's the EC2 instance role (aws-elasticbeanstalk-
// ec2-role, granted PutObject/GetObject on this bucket only), so no AWS
// key/secret ever needs to live in this app's own env vars.
func s3Conn(ctx context.Context) (*s3.Client, error) {
	if s3Client != nil {
		return s3Client, nil
	}
	cfg, err := awsconfig.LoadDefaultConfig(ctx, awsconfig.WithRegion(passportBucketRegion))
	if err != nil {
		return nil, err
	}
	s3Client = s3.NewFromConfig(cfg)
	return s3Client, nil
}

// putPassportObject uploads a passport/ID file to the private bucket under
// key "passports/<filename>" and returns that key — what gets stored in
// users.passport_url from now on, replacing the old local-disk path.
func putPassportObject(ctx context.Context, filename string, body io.Reader, contentType string) (string, error) {
	client, err := s3Conn(ctx)
	if err != nil {
		return "", err
	}
	key := "passports/" + filename
	_, err = client.PutObject(ctx, &s3.PutObjectInput{
		Bucket:      aws.String(passportBucket),
		Key:         aws.String(key),
		Body:        body,
		ContentType: aws.String(contentType),
	})
	if err != nil {
		log.Printf("passport S3 upload failed (bucket=%s key=%s): %v", passportBucket, key, err)
		return "", err
	}
	return key, nil
}

// presignedPassportURL mints a temporary S3 GET URL for an object key,
// valid for passportURLTTL. AWS's own SigV4 signature backs this — the
// same mechanism this package's old local-file HMAC scheme was
// approximating by hand — so there's no custom crypto to maintain anymore.
func presignedPassportURL(ctx context.Context, key string) (string, error) {
	client, err := s3Conn(ctx)
	if err != nil {
		return "", err
	}
	presigner := s3.NewPresignClient(client)
	req, err := presigner.PresignGetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(passportBucket),
		Key:    aws.String(key),
	}, s3.WithPresignExpires(passportURLTTL))
	if err != nil {
		log.Printf("passport S3 presign failed (bucket=%s key=%s): %v", passportBucket, key, err)
		return "", err
	}
	return req.URL, nil
}

// isS3Key reports whether a stored passport_url value is already in the new
// "passports/<filename>" form, as opposed to a pre-migration value (a bare
// local-disk path or an already-signed URL from the short-lived local-file
// scheme this replaces). Old-form values point at files that no longer
// exist on disk after any redeploy, so they're treated as unavailable
// rather than producing a broken link.
func isS3Key(raw string) bool {
	return len(raw) > 10 && raw[:10] == "passports/"
}

func passportContentType(ext string) string {
	switch ext {
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".png":
		return "image/png"
	case ".pdf":
		return "application/pdf"
	default:
		return "application/octet-stream"
	}
}
