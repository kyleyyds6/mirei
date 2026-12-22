package storage

import (
    "context"
    "time"

    "mirei/internal/config"

    "github.com/minio/minio-go/v7"
    "github.com/minio/minio-go/v7/pkg/credentials"
)

type ObjectStorage interface {
    EnsureBucket(ctx context.Context) error
    UploadFile(ctx context.Context, objectKey, filePath, contentType string) error
    PresignGet(ctx context.Context, objectKey string, expiry time.Duration) (string, error)
}

type S3Storage struct {
    client *minio.Client
    bucket string
}

func NewS3Storage(cfg config.Config) (*S3Storage, error) {
    client, err := minio.New(cfg.S3Endpoint, &minio.Options{
        Creds: credentials.NewStaticV4(
            cfg.S3AccessKey,
            cfg.S3SecretKey,
            "",
        ),
        Secure: cfg.S3UseSSL,
        Region: cfg.S3Region,
    })
    if err != nil {
        return nil, err
    }

    return &S3Storage{
        client: client,
        bucket: cfg.S3Bucket,
    }, nil
}

func (s *S3Storage) EnsureBucket(ctx context.Context) error {
    exists, err := s.client.BucketExists(ctx, s.bucket)
    if err != nil {
        return err
    }

    if exists {
        return nil
    }

    return s.client.MakeBucket(
        ctx,
        s.bucket,
        minio.MakeBucketOptions{},
    )
}

func (s *S3Storage) UploadFile(
    ctx context.Context,
    objectKey, filePath, contentType string,
) error {
    _, err := s.client.FPutObject(
        ctx,
        s.bucket,
        objectKey,
        filePath,
        minio.PutObjectOptions{
            ContentType: contentType,
        },
    )
    return err
}

func (s *S3Storage) PresignGet(
    ctx context.Context,
    objectKey string,
    expiry time.Duration,
) (string, error) {
    u, err := s.client.PresignedGetObject(
        ctx,
        s.bucket,
        objectKey,
        expiry,
        nil,
    )
    if err != nil {
        return "", err
    }

    return u.String(), nil
}

