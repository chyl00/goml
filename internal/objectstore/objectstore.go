// Package objectstore 对象存储抽象（数据集内容存储）：MinIO（S3 兼容）实现为主，
// 纯内存实现用于单测与无 MinIO 环境降级。bucket 固定为 datasets，
// 对象键约定 projects/{projectId}/datasets/{datasetId}/vN/{filename}（项目前缀隔离）。
package objectstore

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"

	"base/internal/config"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

// datasetsBucket 数据集内容 bucket（deployments/docker-compose.yml minio-init 创建）
const datasetsBucket = "datasets"

// ErrNotFound 对象不存在（GetObject 未命中）。
var ErrNotFound = errors.New("object not found")

// ObjectInfo PutObject 返回的对象元信息（含内容 SHA-256，供去重与完整性校验）。
type ObjectInfo struct {
	Key    string
	Size   int64
	SHA256 string
}

// ObjectStore 对象存储能力（上传/读取/删除/前缀清理）。
type ObjectStore interface {
	// PutObject 流式写入对象（边读边算 SHA-256，size 未知由实现自决），返回元信息
	PutObject(ctx context.Context, key string, r io.Reader, contentType string) (ObjectInfo, error)
	// GetObject 打开对象读取流（调用方负责 Close）
	GetObject(ctx context.Context, key string) (io.ReadCloser, error)
	// DeleteObject 删除单个对象（不存在不报错，幂等）
	DeleteObject(ctx context.Context, key string) error
	// DeletePrefix 删除前缀下全部对象（删除数据集时清理版本对象）
	DeletePrefix(ctx context.Context, prefix string) error
}

// New 按配置创建 MinIO 客户端；endpoint 为空时返回 nil（数据集上传降级 503，读写元数据不受影响）。
func New(cfg config.MinioConfig) ObjectStore {
	endpoint := strings.TrimSpace(cfg.Endpoint)
	if endpoint == "" {
		return nil
	}
	cli, err := minio.New(endpoint, &minio.Options{
		Creds:  credentials.NewStaticV4(strings.TrimSpace(cfg.AccessKey), strings.TrimSpace(cfg.SecretKey), ""),
		Secure: strings.HasPrefix(endpoint, "https://"),
	})
	if err != nil {
		return nil
	}
	return &minioStore{cli: cli}
}

// minioStore MinIO（S3 兼容）实现：PutObject 用 TeeReader 边传边算哈希（size=-1 走分片流式上传）。
type minioStore struct {
	cli *minio.Client
}

func (s *minioStore) PutObject(ctx context.Context, key string, r io.Reader, contentType string) (ObjectInfo, error) {
	hasher := sha256.New()
	if _, err := s.cli.PutObject(ctx, datasetsBucket, key, io.TeeReader(r, hasher), -1, minio.PutObjectOptions{
		ContentType: contentType,
	}); err != nil {
		return ObjectInfo{}, fmt.Errorf("put object %s: %w", key, err)
	}
	info, err := s.cli.StatObject(ctx, datasetsBucket, key, minio.StatObjectOptions{})
	if err != nil {
		return ObjectInfo{}, fmt.Errorf("stat object %s: %w", key, err)
	}
	return ObjectInfo{Key: key, Size: info.Size, SHA256: hex.EncodeToString(hasher.Sum(nil))}, nil
}

func (s *minioStore) GetObject(ctx context.Context, key string) (io.ReadCloser, error) {
	obj, err := s.cli.GetObject(ctx, datasetsBucket, key, minio.GetObjectOptions{})
	if err != nil {
		return nil, fmt.Errorf("get object %s: %w", key, err)
	}
	// 先读 1 字节探测存在性，避免调用方拿到延迟错误
	if _, err := obj.Read(make([]byte, 1)); err != nil {
		obj.Close()
		if errors.Is(err, io.EOF) || isMinioNotFound(err) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("get object %s: %w", key, err)
	}
	if _, err := obj.Seek(0, io.SeekStart); err != nil {
		obj.Close()
		return nil, fmt.Errorf("seek object %s: %w", key, err)
	}
	return obj, nil
}

func isMinioNotFound(err error) bool {
	var respErr minio.ErrorResponse
	return errors.As(err, &respErr) && respErr.Code == "NoSuchKey"
}

func (s *minioStore) DeleteObject(ctx context.Context, key string) error {
	if err := s.cli.RemoveObject(ctx, datasetsBucket, key, minio.RemoveObjectOptions{}); err != nil {
		return fmt.Errorf("delete object %s: %w", key, err)
	}
	return nil
}

func (s *minioStore) DeletePrefix(ctx context.Context, prefix string) error {
	ch := make(chan minio.ObjectInfo, 64)
	go func() {
		defer close(ch)
		objs := s.cli.ListObjects(ctx, datasetsBucket, minio.ListObjectsOptions{Prefix: prefix, Recursive: true})
		for obj := range objs {
			if obj.Err != nil {
				return
			}
			ch <- obj
		}
	}()
	for err := range s.cli.RemoveObjects(ctx, datasetsBucket, ch, minio.RemoveObjectsOptions{}) {
		if err.Err != nil {
			return fmt.Errorf("delete prefix %s: %w", prefix, err.Err)
		}
	}
	return nil
}

// NewMemory 纯内存实现：单测与无 MinIO 环境的替身（内容全量驻留内存，仅限小文件场景）。
type memoryStore struct {
	mu      sync.Mutex
	objects map[string][]byte
}

// NewMemory 创建内存对象存储。
func NewMemory() ObjectStore {
	return &memoryStore{objects: map[string][]byte{}}
}

func (s *memoryStore) PutObject(_ context.Context, key string, r io.Reader, _ string) (ObjectInfo, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return ObjectInfo{}, fmt.Errorf("read object %s: %w", key, err)
	}
	s.mu.Lock()
	s.objects[key] = data
	s.mu.Unlock()
	sum := sha256.Sum256(data)
	return ObjectInfo{Key: key, Size: int64(len(data)), SHA256: hex.EncodeToString(sum[:])}, nil
}

func (s *memoryStore) GetObject(_ context.Context, key string) (io.ReadCloser, error) {
	s.mu.Lock()
	data, ok := s.objects[key]
	s.mu.Unlock()
	if !ok {
		return nil, ErrNotFound
	}
	return io.NopCloser(bytes.NewReader(data)), nil
}

func (s *memoryStore) DeleteObject(_ context.Context, key string) error {
	s.mu.Lock()
	delete(s.objects, key)
	s.mu.Unlock()
	return nil
}

func (s *memoryStore) DeletePrefix(_ context.Context, prefix string) error {
	s.mu.Lock()
	for k := range s.objects {
		if strings.HasPrefix(k, prefix) {
			delete(s.objects, k)
		}
	}
	s.mu.Unlock()
	return nil
}
