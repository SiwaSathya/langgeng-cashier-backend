package service

import (
	"context"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

type StorageService interface {
	UploadFile(ctx context.Context, folder string, filename string, reader io.Reader, size int64, contentType string) (string, error)
}

type MinIOStorageService struct {
	client           *minio.Client
	bucket           string
	publicURL        string
	uploadDir        string
	useLocalFallback bool
}

func NewStorageService() StorageService {
	endpoint := strings.TrimSpace(os.Getenv("MINIO_ENDPOINT"))
	if endpoint == "" {
		endpoint = strings.TrimSpace(os.Getenv("MINIO_URL"))
		endpoint = strings.TrimPrefix(endpoint, "http://")
		endpoint = strings.TrimPrefix(endpoint, "https://")
	}
	accessKey := strings.TrimSpace(os.Getenv("MINIO_ACCESS_KEY"))
	if accessKey == "" {
		accessKey = strings.TrimSpace(os.Getenv("MINIO_KEY"))
	}
	secretKey := strings.TrimSpace(os.Getenv("MINIO_SECRET_KEY"))
	if secretKey == "" {
		secretKey = strings.TrimSpace(os.Getenv("MINIO_SECRET"))
	}
	bucket := strings.TrimSpace(os.Getenv("MINIO_BUCKET"))
	if bucket == "" {
		bucket = "stock-opname"
	}
	useSSL := strings.ToLower(strings.TrimSpace(os.Getenv("MINIO_USE_SSL"))) == "true"
	publicURL := strings.TrimRight(strings.TrimSpace(os.Getenv("MINIO_PUBLIC_URL")), "/")
	if publicURL == "" && os.Getenv("MINIO_URL") != "" {
		publicURL = strings.TrimRight(strings.TrimSpace(os.Getenv("MINIO_URL")), "/")
	}
	uploadDir := strings.TrimSpace(os.Getenv("UPLOAD_DIR"))
	if uploadDir == "" {
		uploadDir = "./uploads"
	}

	storage := &MinIOStorageService{
		bucket:           bucket,
		publicURL:        publicURL,
		uploadDir:        uploadDir,
		useLocalFallback: true,
	}

	if endpoint != "" && accessKey != "" && secretKey != "" {
		minioClient, err := minio.New(endpoint, &minio.Options{
			Creds:  credentials.NewStaticV4(accessKey, secretKey, ""),
			Secure: useSSL,
		})
		if err == nil {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()

			exists, errBucket := minioClient.BucketExists(ctx, bucket)
			if errBucket == nil {
				if !exists {
					_ = minioClient.MakeBucket(ctx, bucket, minio.MakeBucketOptions{})
				}
				storage.client = minioClient
				storage.useLocalFallback = false
				log.Printf("[STORAGE] MinIO Storage aktif terhubung ke '%s', bucket '%s'", endpoint, bucket)
				return storage
			} else {
				log.Printf("[STORAGE] MinIO belum siap (%v), menggunakan fallback penyimpanan lokal (%s)", errBucket, uploadDir)
			}
		} else {
			log.Printf("[STORAGE] Gagal inisialisasi MinIO client (%v), menggunakan fallback penyimpanan lokal (%s)", err, uploadDir)
		}
	} else {
		log.Printf("[STORAGE] Kredensial MinIO belum diset lengkap di .env, menggunakan fallback penyimpanan lokal (%s)", uploadDir)
	}

	return storage
}

func (s *MinIOStorageService) UploadFile(ctx context.Context, folder string, filename string, reader io.Reader, size int64, contentType string) (string, error) {
	// Sanitasi folder (cegah path traversal & karakter tidak sah)
	cleanFolder := strings.ToLower(strings.TrimSpace(folder))
	cleanFolder = strings.Map(func(r rune) rune {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			return r
		}
		return -1
	}, cleanFolder)
	if cleanFolder == "" {
		cleanFolder = "opname"
	}

	// Whitelist ekstensi gambar aman & gunakan nama file murni random UUID (abaikan nama file asli dari client)
	ext := strings.ToLower(filepath.Ext(filename))
	switch ext {
	case ".jpg", ".jpeg", ".png", ".webp":
	default:
		if contentType == "image/png" {
			ext = ".png"
		} else {
			ext = ".jpg"
		}
	}

	now := time.Now()
	objectName := fmt.Sprintf("%s/%04d/%02d/%s%s", cleanFolder, now.Year(), int(now.Month()), uuid.New().String(), ext)

	// Jika MinIO aktif dan berhasil terkoneksi
	if !s.useLocalFallback && s.client != nil {
		if contentType == "" {
			contentType = "application/octet-stream"
		}
		_, err := s.client.PutObject(ctx, s.bucket, objectName, reader, size, minio.PutObjectOptions{
			ContentType:  contentType,
			CacheControl: "public, max-age=31536000, immutable",
		})
		if err == nil {
			if s.publicURL != "" {
				return fmt.Sprintf("%s/%s/%s", s.publicURL, s.bucket, objectName), nil
			}
			endpoint := strings.TrimSpace(os.Getenv("MINIO_ENDPOINT"))
			scheme := "http"
			if strings.ToLower(strings.TrimSpace(os.Getenv("MINIO_USE_SSL"))) == "true" {
				scheme = "https"
			}
			return fmt.Sprintf("%s://%s/%s/%s", scheme, endpoint, s.bucket, objectName), nil
		}
		log.Printf("[STORAGE] Gagal upload ke MinIO (%v), beralih ke penyimpanan lokal", err)
	}

	// Fallback penyimpanan lokal
	localDestPath := filepath.Join(s.uploadDir, filepath.FromSlash(objectName))
	if err := os.MkdirAll(filepath.Dir(localDestPath), 0755); err != nil {
		return "", fmt.Errorf("gagal membuat folder upload lokal: %w", err)
	}

	dstFile, err := os.Create(localDestPath)
	if err != nil {
		return "", fmt.Errorf("gagal membuat file lokal: %w", err)
	}
	defer dstFile.Close()

	if _, err := io.Copy(dstFile, reader); err != nil {
		return "", fmt.Errorf("gagal menyimpan file ke lokal: %w", err)
	}

	return "/" + filepath.ToSlash(localDestPath), nil
}
