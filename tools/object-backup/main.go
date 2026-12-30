// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

// Команда object-backup копирует текущие версии приватных объектов и проверяет возможность их
// восстановления.
package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

// object описывает один файл резервной копии без указания произвольных локальных путей.  Key —
// ключ хранилища, File — локальное имя файла, SHA256 — его дайджест, Size — количество байт,
// ContentType — исходный тип носителя.
type object struct {
	Key         string `json:"key"`
	File        string `json:"file"`
	SHA256      string `json:"sha256"`
	Size        int64  `json:"size"`
	ContentType string `json:"contentType"`
}

// manifest привязывает скопированные текущие объекты к исходному сегменту и времени создания.
// SchemaVersion определяет формат, Bucket — источник, CreatedAt — это UTC, а в Objects
// перечисляются скопированные файлы.
type manifest struct {
	SchemaVersion int      `json:"schemaVersion"`
	Bucket        string   `json:"bucket"`
	CreatedAt     string   `json:"createdAt"`
	Objects       []object `json:"objects"`
}

// main запускает команду резервного копирования объектов и сообщает о сбоях при запуске или
// выполнении.
func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "object backup failed:", err)
		os.Exit(1)
	}
}

// run проверяет команду резервного копирования, восстановления или верификации и создает
// изолированный клиент на основе настроек среды, контролируемых оператором.
//
// @Parameters:
//   - args: Аргументы командной строки, процесса или протокола.
//
// @returns:
//   - result1: nil — в случае успеха; в противном случае — ошибка валидации, доступа,
//     передачи данных или сохранения.
func run(args []string) error {
	if len(args) == 0 {
		return errors.New("operation backup, restore or verify is required")
	}
	flags := flag.NewFlagSet("object-backup", flag.ContinueOnError)
	dir := flags.String("dir", "", "private backup directory")
	bucket := flags.String("bucket", os.Getenv("MINIO_BUCKET"), "source or empty restore bucket")
	timeout := flags.Duration("timeout", time.Hour, "total operation deadline")
	if flags.Parse(args[1:]) != nil || *dir == "" || *bucket == "" || *timeout <= 0 || *timeout > 24*time.Hour {
		return errors.New("valid directory, bucket and timeout are required")
	}
	endpoint, user, password := os.Getenv("MINIO_ENDPOINT"), os.Getenv("MINIO_ROOT_USER"), os.Getenv("MINIO_ROOT_PASSWORD")
	if endpoint == "" || user == "" || password == "" {
		return errors.New("external storage credentials are required")
	}
	client, err := minio.New(endpoint, &minio.Options{Creds: credentials.NewStaticV4(user, password, ""), Secure: os.Getenv("MINIO_USE_SSL") == "true"})
	if err != nil {
		return errors.New("invalid storage configuration")
	}
	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()
	switch args[0] {
	case "backup":
		return backup(ctx, client, *bucket, *dir)
	case "restore", "verify":
		root, err := os.OpenRoot(*dir)
		if err != nil {
			return errors.New("backup directory unavailable")
		}
		defer root.Close()
		m, err := readManifest(root)
		if err != nil {
			return err
		}
		if args[0] == "restore" {
			if err = restore(ctx, client, *bucket, root, m); err != nil {
				return err
			}
		}
		return verify(ctx, client, *bucket, m)
	default:
		return errors.New("unknown operation")
	}
}

// backup копирует текущие частные версии объектов и публикует манифест только после успешного
// выполнения всех операций чтения.
//
// @Parameters:
//   - ctx: Контекст, контролирующий отмену, сроки и продолжительность выполнения операции.
//   - client: Частный S3--совместимый клиент, настроенный для резервного копирования или
//     восстановления.
//   - bucket: Бакет-хранилище для частного объектного хранилища.
//   - dir: Проверенный локальный каталог.
//
// @returns:
//   - result1: nil — в случае успеха; в противном случае — ошибка валидации, доступа,
//     передачи данных или сохранения.
func backup(ctx context.Context, client *minio.Client, bucket, dir string) error {
	if err := os.Mkdir(dir, 0700); err != nil {
		return errors.New("backup directory must not already exist")
	}
	m := manifest{SchemaVersion: 1, Bucket: bucket, CreatedAt: time.Now().UTC().Format(time.RFC3339), Objects: []object{}}
	for entry := range client.ListObjects(ctx, bucket, minio.ListObjectsOptions{Recursive: true}) {
		if entry.Err != nil {
			return errors.New("object enumeration failed")
		}
		if len(m.Objects) >= 1_000_000 {
			return errors.New("backup object limit exceeded")
		}
		keyHash := sha256.Sum256([]byte(entry.Key))
		name := hex.EncodeToString(keyHash[:]) + ".bin"
		options := minio.GetObjectOptions{}
		if options.SetMatchETag(entry.ETag) != nil {
			return errors.New("invalid source object version")
		}
		source, err := client.GetObject(ctx, bucket, entry.Key, options)
		if err != nil {
			return errors.New("object read failed")
		}
		info, err := source.Stat()
		if err != nil {
			source.Close()
			return errors.New("object metadata read failed")
		}
		file, err := os.OpenFile(filepath.Join(dir, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			source.Close()
			return errors.New("backup file creation failed")
		}
		hash := sha256.New()
		size, copyErr := io.Copy(io.MultiWriter(file, hash), source)
		closeErr := file.Close()
		source.Close()
		if copyErr != nil || closeErr != nil || size != info.Size {
			return errors.New("backup object changed or copy failed")
		}
		m.Objects = append(m.Objects, object{Key: entry.Key, File: name, SHA256: hex.EncodeToString(hash.Sum(nil)), Size: size, ContentType: info.ContentType})
	}
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil || len(data) >= 64<<20 || ctx.Err() != nil || os.WriteFile(filepath.Join(dir, "manifest.json"), append(data, '\n'), 0600) != nil {
		return errors.New("manifest creation failed")
	}
	fmt.Printf("backed up %d current objects\n", len(m.Objects))
	return nil
}

var filePattern = regexp.MustCompile(`^[a-f0-9]{64}\.bin$`)
var hashPattern = regexp.MustCompile(`^[a-f0-9]{64}$`)

// openBackupFile привязывает проверку типа и размера к открытому файлу внутри каталога.
//
// @Parameters:
//   - root: открытый корневой каталог резервной копии.
//   - name: относительный путь к файлу резервной копии.
func openBackupFile(root *os.Root, name string) (*os.File, os.FileInfo, error) {
	before, err := root.Lstat(name)
	if err != nil || !before.Mode().IsRegular() {
		return nil, nil, errors.New("backup entry must be a regular file")
	}
	file, err := root.Open(name)
	if err != nil {
		return nil, nil, errors.New("backup file unreadable")
	}
	info, err := file.Stat()
	if err != nil || !os.SameFile(before, info) || !info.Mode().IsRegular() {
		file.Close()
		return nil, nil, errors.New("backup file changed while opening")
	}
	return file, info, nil
}

// openVerified открывает проверенную резервную копию для загрузки через тот же дескриптор, по
// которому вычислена контрольная сумма.
//
// @Parameters:
//   - root: открытый корневой каталог резервной копии.
func (entry object) openVerified(root *os.Root) (*os.File, error) {
	file, info, err := openBackupFile(root, entry.File)
	if err != nil {
		return nil, err
	}
	if info.Size() != entry.Size {
		file.Close()
		return nil, errors.New("backup file has wrong size")
	}
	hash := sha256.New()
	n, err := io.Copy(hash, io.LimitReader(file, entry.Size))
	if err != nil || n != entry.Size || hex.EncodeToString(hash.Sum(nil)) != entry.SHA256 {
		file.Close()
		return nil, errors.New("backup checksum mismatch")
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		file.Close()
		return nil, errors.New("backup file unreadable")
	}
	return file, nil
}

// readManifest проверяет пути резервного копирования, уникальность объектов и контрольные суммы
// перед попыткой восстановления.
//
// @Parameters:
//   - root: Открытый каталог резервной копии.
//
// @returns:
//   - result1: Полученный манифест.
//   - result2: nil — в случае успеха; в противном случае — ошибка валидации, доступа,
//     передачи данных или сохранения.
func readManifest(root *os.Root) (manifest, error) {
	var m manifest
	file, info, err := openBackupFile(root, "manifest.json")
	if err != nil {
		return m, errors.New("backup manifest is missing")
	}
	defer file.Close()
	if info.Size() > 64<<20 {
		return m, errors.New("backup manifest exceeds size limit")
	}
	decoder := json.NewDecoder(io.LimitReader(file, (64<<20)+1))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&m) != nil || decoder.Decode(new(any)) != io.EOF || m.SchemaVersion != 1 || m.Bucket == "" || len(m.Objects) > 1_000_000 {
		return m, errors.New("invalid backup manifest")
	}
	keys, files := map[string]bool{}, map[string]bool{}
	for _, entry := range m.Objects {
		if entry.Key == "" || keys[entry.Key] || files[entry.File] || !filePattern.MatchString(entry.File) || !hashPattern.MatchString(entry.SHA256) || entry.Size < 0 {
			return m, errors.New("invalid backup entry")
		}
		keys[entry.Key], files[entry.File] = true, true
		f, err := entry.openVerified(root)
		if err != nil {
			return m, err
		}
		f.Close()
	}
	return m, nil
}

// restore загружает проверенную резервную копию только в новое или пустое частное хранилище, не
// перезаписывая существующие данные.
//
// @Parameters:
//   - ctx: Контекст, контролирующий отмену, сроки и продолжительность выполнения операции.
//   - client: Частный S3--совместимый клиент, настроенный для резервного копирования или
//     восстановления.
//   - bucket: Бакет-хранилище для частного объектного хранилища.
//   - root: Открытый каталог резервной копии.
//   - m: Подтвержденный манифест резервного копирования или состояние медиафайлов в
//     соответствии с их типом.
//
// @returns:
//   - result1: nil — в случае успеха; в противном случае — ошибка валидации, доступа,
//     передачи данных или сохранения.
func restore(ctx context.Context, client *minio.Client, bucket string, root *os.Root, m manifest) error {
	exists, err := client.BucketExists(ctx, bucket)
	if err != nil {
		return errors.New("restore bucket check failed")
	}
	if !exists {
		if client.MakeBucket(ctx, bucket, minio.MakeBucketOptions{}) != nil {
			return errors.New("restore bucket creation failed")
		}
	}
	for range client.ListObjects(ctx, bucket, minio.ListObjectsOptions{Recursive: true, WithVersions: true}) {
		return errors.New("restore target must be empty and readable, including object versions")
	}
	policy, err := client.GetBucketPolicy(ctx, bucket)
	if err != nil || policy != "" {
		return errors.New("restore target must have no public bucket policy")
	}
	for _, entry := range m.Objects {
		options := minio.PutObjectOptions{ContentType: entry.ContentType}
		options.SetMatchETagExcept("*")
		file, err := entry.openVerified(root)
		if err != nil {
			return err
		}
		_, err = client.PutObject(ctx, bucket, entry.Key, file, entry.Size, options)
		file.Close()
		if err != nil {
			return errors.New("restore upload failed; target retained for diagnosis")
		}
	}
	return nil
}

// verify считывает восстановленные объекты и сверяет их байты и ограниченный подписанный доступ
// с манифестом резервной копии.
//
// @Parameters:
//   - ctx: Контекст, контролирующий отмену, сроки и продолжительность выполнения операции.
//   - client: Частный S3--совместимый клиент, настроенный для резервного копирования или
//     восстановления.
//   - bucket: Бакет-хранилище для частного объектного хранилища.
//   - m: Подтвержденный манифест резервного копирования или состояние медиафайлов в
//     соответствии с их типом.
//
// @returns:
//   - result1: nil — в случае успеха; в противном случае — ошибка валидации, доступа,
//     передачи данных или сохранения.
func verify(ctx context.Context, client *minio.Client, bucket string, m manifest) error {
	policy, err := client.GetBucketPolicy(ctx, bucket)
	if err != nil || policy != "" {
		return errors.New("restored bucket privacy check failed")
	}
	for _, entry := range m.Objects {
		stream, err := client.GetObject(ctx, bucket, entry.Key, minio.GetObjectOptions{})
		if err != nil {
			return errors.New("restored object read failed")
		}
		hash := sha256.New()
		size, err := io.Copy(hash, stream)
		stream.Close()
		if err != nil || size != entry.Size || hex.EncodeToString(hash.Sum(nil)) != entry.SHA256 {
			return errors.New("restored object checksum mismatch")
		}
	}
	if len(m.Objects) > 0 {
		u, err := client.PresignedGetObject(ctx, bucket, m.Objects[0].Key, time.Minute, nil)
		if err != nil {
			return errors.New("restored object signing failed")
		}
		httpClient := &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		for _, signed := range []bool{true, false} {
			if !signed {
				u.RawQuery = ""
			}
			request, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
			if err != nil {
				return errors.New("restore access request failed")
			}
			response, err := httpClient.Do(request)
			if err != nil {
				return errors.New("restore access check failed")
			}
			io.Copy(io.Discard, io.LimitReader(response.Body, 8192))
			response.Body.Close()
			if (signed && response.StatusCode != http.StatusOK) || (!signed && response.StatusCode != http.StatusForbidden) {
				return errors.New("signed or anonymous access policy failed")
			}
		}
	}
	fmt.Printf("verified %d restored objects; checksums and bucket policy passed; signed/anonymous access checked when non-empty\n", len(m.Objects))
	return nil
}
