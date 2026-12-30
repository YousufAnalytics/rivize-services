package services

import (
	"context"
	"fmt"
	"mime/multipart"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/google/uuid"
)

type B2Storage struct {
	Client   *s3.Client
	Bucket   string
	Endpoint string
}

func NewB2Storage() (*B2Storage, error) {
	keyID := os.Getenv("B2_KEY_ID")
	appKey := os.Getenv("B2_APPLICATION_KEY")
	bucket := os.Getenv("B2_BUCKET_NAME")
	endpoint := strings.TrimSuffix(os.Getenv("B2_ENDPOINT"), "/")
	region := os.Getenv("B2_REGION")

	if keyID == "" || appKey == "" || bucket == "" || endpoint == "" || region == "" {
		return nil, fmt.Errorf("missing required B2 environment variables")
	}

	cfg, err := config.LoadDefaultConfig(
		context.Background(),
		config.WithRegion(region),
		config.WithCredentialsProvider(
			credentials.NewStaticCredentialsProvider(keyID, appKey, ""),
		),
	)
	if err != nil {
		return nil, fmt.Errorf("failed to load B2 config: %w", err)
	}

	client := s3.NewFromConfig(cfg, func(o *s3.Options) {
		o.BaseEndpoint = aws.String(endpoint)
		o.UsePathStyle = true // Required for Backblaze B2 S3 compatibility
	})

	return &B2Storage{
		Client:   client,
		Bucket:   bucket,
		Endpoint: endpoint,
	}, nil
}

// UploadFile uploads a multipart image file to B2 and returns its public HTTPS URL.
func (s *B2Storage) UploadFile(ctx context.Context, fileHeader *multipart.FileHeader, folder string) (string, error) {
	file, err := fileHeader.Open()
	if err != nil {
		return "", fmt.Errorf("failed to open uploaded file: %w", err)
	}
	defer file.Close()

	ext := strings.ToLower(filepath.Ext(fileHeader.Filename))
	if ext == "" {
		ext = ".png"
	}

	key := fmt.Sprintf("%s/%d-%s%s", strings.Trim(folder, "/"), time.Now().Unix(), uuid.NewString()[:8], ext)

	contentType := fileHeader.Header.Get("Content-Type")
	if contentType == "" {
		contentType = "application/octet-stream"
	}

	_, err = s.Client.PutObject(ctx, &s3.PutObjectInput{
		Bucket:      aws.String(s.Bucket),
		Key:         aws.String(key),
		Body:        file,
		ContentType: aws.String(contentType),
	})
	if err != nil {
		return "", fmt.Errorf("failed to upload to B2: %w", err)
	}

	// Path-style public URL for Backblaze B2
	publicURL := fmt.Sprintf("%s/%s/%s", s.Endpoint, s.Bucket, key)
	return publicURL, nil
}

// SignURL turns a stored private B2 URL into a temporary presigned GET URL.
// If the URL doesn't belong to this B2 bucket (e.g. an old URL), it returns it unchanged.
func (s *B2Storage) SignURL(ctx context.Context, rawURL string, duration time.Duration) string {
	prefix := fmt.Sprintf("%s/%s/", s.Endpoint, s.Bucket)
	if !strings.HasPrefix(rawURL, prefix) {
		return rawURL
	}

	key := strings.TrimPrefix(rawURL, prefix)
	// Strip any existing query params just in case
	if idx := strings.Index(key, "?"); idx != -1 {
		key = key[:idx]
	}

	presignClient := s3.NewPresignClient(s.Client)
	req, err := presignClient.PresignGetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(s.Bucket),
		Key:    aws.String(key),
	}, s3.WithPresignExpires(duration))
	if err != nil {
		return rawURL
	}

	return req.URL
}
