// MeetSpace
// Copyright 2026 Alexander Yanitskiy
// Author: Alexander Yanitskiy
// Email: janickiy@mail.ru
// Telegram: @janickiy (https://t.me/janickiy)
// Website: https://janickiy.com/
// Licensed under the Apache License, Version 2.0.

package main

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
)

// TestBackupManifestAcceptsOnlyRegularBoundedFile проверяет, что манифест резервной копии читается
// только из обычного файла допустимого размера.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestBackupManifestAcceptsOnlyRegularBoundedFile(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	fixture := []byte(`{"schemaVersion":1,"bucket":"fixture","objects":[]}`)
	if err := os.WriteFile(filepath.Join(dir, "copy.json"), fixture, 0600); err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(dir, "manifest.json")
	if err := os.Symlink("copy.json", name); err != nil {
		t.Fatal(err)
	}
	if _, err := readManifest(root); err == nil {
		t.Fatal("accepted a symbolic link as the manifest")
	}
	if err := os.Remove(name); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, fixture, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := readManifest(root); err != nil {
		t.Fatalf("rejected regular manifest: %v", err)
	}
	if err := os.Truncate(name, (64<<20)+1); err != nil {
		t.Fatal(err)
	}
	if _, err := readManifest(root); err == nil {
		t.Fatal("accepted oversized manifest")
	}
}

// TestBackupObjectVerifiedOnEveryOpen проверяет контроль целостности и перемотку файла
// резервной копии при каждом открытии.
//
// @Parameters:
//   - t: Объект теста для проверок и сообщений об ошибках.
func TestBackupObjectVerifiedOnEveryOpen(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	const name = "fixture.bin"
	data := []byte("first")
	entry := object{File: name, Size: int64(len(data)), SHA256: fmt.Sprintf("%x", sha256.Sum256(data))}
	if err := root.WriteFile(name, data, 0600); err != nil {
		t.Fatal(err)
	}
	f, err := entry.openVerified(root)
	if err != nil {
		t.Fatal(err)
	}
	verified, err := io.ReadAll(f)
	f.Close()
	if err != nil || !bytes.Equal(verified, data) {
		t.Fatalf("verified file was not rewound: %v", err)
	}
	if err := root.WriteFile(name, []byte("other"), 0600); err != nil {
		t.Fatal(err)
	}
	if f, err := entry.openVerified(root); err == nil {
		f.Close()
		t.Fatal("accepted different content with the same size")
	}
}
