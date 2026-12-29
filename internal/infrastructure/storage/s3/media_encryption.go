package s3

import (
	"bytes"
	"context"
	"errors"
	"io"

	"github.com/janickiy/meet-space/internal/domain/media"
	"github.com/minio/minio-go/v7"
)

func (c *Client) PutEncryptedPart(ctx context.Context, key string, data []byte) error {
	_, err := c.minio.PutObject(ctx, c.bucket, key, bytes.NewReader(data), int64(len(data)), minio.PutObjectOptions{
		ContentType: "application/octet-stream", DisableMultipart: true,
	})
	return err
}

func (c *Client) ReadEncryptedPart(ctx context.Context, key string) ([]byte, error) {
	object, err := c.minio.GetObject(ctx, c.bucket, key, minio.GetObjectOptions{})
	if err != nil {
		return nil, err
	}
	defer object.Close()
	data, err := io.ReadAll(io.LimitReader(object, media.MaxRecordingPartSize+1))
	if len(data) > media.MaxRecordingPartSize {
		return nil, errors.New("oversized encrypted recording part")
	}
	return data, err
}
