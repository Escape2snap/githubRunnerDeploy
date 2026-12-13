package install

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"sync/atomic"
	"testing"
)

type archiveEntry struct {
	name string
	mode int64
	body string
	link string
	kind byte
}

func buildArchive(t *testing.T, entries []archiveEntry) []byte {
	t.Helper()
	var buffer bytes.Buffer
	gzipWriter := gzip.NewWriter(&buffer)
	tarWriter := tar.NewWriter(gzipWriter)
	for _, entry := range entries {
		kind := entry.kind
		if kind == 0 {
			kind = tar.TypeReg
		}
		header := &tar.Header{
			Name:     entry.name,
			Mode:     entry.mode,
			Size:     int64(len(entry.body)),
			Typeflag: kind,
			Linkname: entry.link,
		}
		if kind == tar.TypeDir {
			header.Size = 0
		}
		if err := tarWriter.WriteHeader(header); err != nil {
			t.Fatal(err)
		}
		if kind == tar.TypeReg && entry.body != "" {
			if _, err := io.WriteString(tarWriter, entry.body); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tarWriter.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gzipWriter.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

func testArchive(t *testing.T) []byte {
	return buildArchive(t, []archiveEntry{
		{name: "bin/", mode: 0o755, kind: tar.TypeDir},
		{name: "bin/Runner.Listener", mode: 0o755, body: "runner binary\n"},
		{name: "config.sh", mode: 0o755, body: "#!/bin/bash\nexit 0\n"},
		{name: "run.sh", mode: 0o755, body: "#!/bin/bash\nexit 0\n"},
		{name: "externals/readme.txt", mode: 0o644, body: "shared content\n"},
	})
}

func TestInstallerDownloadsOnceAndLinks(t *testing.T) {
	payload := testArchive(t)
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		requests.Add(1)
		writer.WriteHeader(http.StatusOK)
		_, _ = writer.Write(payload)
	}))
	defer server.Close()
	root := t.TempDir()
	installer := &Installer{
		Root:        root,
		Version:     "2.338.2",
		DownloadURL: server.URL + "/actions-runner-linux-x64-2.338.2.tar.gz",
		HTTPClient:  server.Client(),
		Out:         io.Discard,
	}
	packageDir, err := installer.Ensure(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if requests.Load() != 1 {
		t.Fatalf("requests = %d", requests.Load())
	}
	if packageDir != installer.PackageDir() {
		t.Fatalf("package dir = %s", packageDir)
	}
	if _, err := os.Stat(filepath.Join(packageDir, ".ghrd-complete")); err != nil {
		t.Fatal(err)
	}
	if _, err := installer.Ensure(context.Background()); err != nil {
		t.Fatal(err)
	}
	if requests.Load() != 1 {
		t.Fatalf("package was downloaded again: %d", requests.Load())
	}
	if _, err := os.Stat(filepath.Join(root, "cache", "2.338.2")); err != nil {
		t.Fatalf("versioned cache directory missing: %v", err)
	}

	instance := filepath.Join(root, "runners", "example-org-runner-0123abcd-ac1d")
	if err := LinkTree(packageDir, instance); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(instance, ".ghrd-complete")); !os.IsNotExist(err) {
		t.Fatalf("marker was linked into instance: %v", err)
	}
	sourceInfo, err := os.Stat(filepath.Join(packageDir, "bin", "Runner.Listener"))
	if err != nil {
		t.Fatal(err)
	}
	targetInfo, err := os.Stat(filepath.Join(instance, "bin", "Runner.Listener"))
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(sourceInfo, targetInfo) {
		t.Fatal("runner binary is not hard-linked")
	}
	sourceInfo, err = os.Stat(filepath.Join(packageDir, "externals", "readme.txt"))
	if err != nil {
		t.Fatal(err)
	}
	targetInfo, err = os.Stat(filepath.Join(instance, "externals", "readme.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(sourceInfo, targetInfo) {
		t.Fatal("shared file is not hard-linked")
	}
	if err := os.WriteFile(filepath.Join(instance, ".runner"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(packageDir, ".runner")); !os.IsNotExist(err) {
		t.Fatalf("instance mutable file leaked into package: %v", err)
	}
}

func TestInstallerChecksumMismatch(t *testing.T) {
	payload := testArchive(t)
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		_, _ = writer.Write(payload)
	}))
	defer server.Close()
	installer := &Installer{
		Root:        t.TempDir(),
		Version:     "2.338.2",
		DownloadURL: server.URL + "/runner.tar.gz",
		SHA256:      stringsOfLength("0", 64),
		HTTPClient:  server.Client(),
		Out:         io.Discard,
	}
	if _, err := installer.Ensure(context.Background()); err == nil {
		t.Fatal("expected checksum error")
	}
}

func TestInstallerSHA256(t *testing.T) {
	payload := testArchive(t)
	sum := sha256.Sum256(payload)
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		_, _ = writer.Write(payload)
	}))
	defer server.Close()
	installer := &Installer{
		Root:        t.TempDir(),
		Version:     "2.338.2",
		DownloadURL: server.URL + "/runner.tar.gz",
		SHA256:      hex.EncodeToString(sum[:]),
		HTTPClient:  server.Client(),
		Out:         io.Discard,
	}
	if _, err := installer.Ensure(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestExtractRejectsTraversal(t *testing.T) {
	payload := buildArchive(t, []archiveEntry{{name: "../escape.txt", mode: 0o644, body: "bad"}})
	root := t.TempDir()
	archivePath := filepath.Join(root, "bad.tar.gz")
	if err := os.WriteFile(archivePath, payload, 0o600); err != nil {
		t.Fatal(err)
	}
	destination := filepath.Join(root, "out")
	if err := os.Mkdir(destination, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := extractTarGz(archivePath, destination); err == nil {
		t.Fatal("expected traversal error")
	}
	if _, err := os.Stat(filepath.Join(root, "escape.txt")); !os.IsNotExist(err) {
		t.Fatal("archive escaped destination")
	}
}

func TestExtractRejectsAbsoluteSymlink(t *testing.T) {
	payload := buildArchive(t, []archiveEntry{{name: "bad-link", mode: 0o777, kind: tar.TypeSymlink, link: "/etc/passwd"}})
	root := t.TempDir()
	archivePath := filepath.Join(root, "bad.tar.gz")
	if err := os.WriteFile(archivePath, payload, 0o600); err != nil {
		t.Fatal(err)
	}
	destination := filepath.Join(root, "out")
	if err := os.Mkdir(destination, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := extractTarGz(archivePath, destination); err == nil {
		t.Fatal("expected absolute symlink error")
	}
}

func TestSafeArchivePath(t *testing.T) {
	valid := map[string]string{
		"./bin/runner":  filepath.Join("bin", "runner"),
		"bin\\\\runner": filepath.Join("bin", "runner"),
		"./":            "",
	}
	for input, want := range valid {
		got, err := safeArchivePath(input)
		if err != nil {
			t.Fatalf("%q: %v", input, err)
		}
		if got != want {
			t.Fatalf("%q = %q, want %q", input, got, want)
		}
	}
	for _, input := range []string{"../x", "/abs", "a/../../x"} {
		if _, err := safeArchivePath(input); err == nil {
			t.Fatalf("expected error for %q", input)
		}
	}
}

func TestValidateVersion(t *testing.T) {
	if err := validateVersion("2.338.2"); err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"", "..", "a/b", "a\\\\b"} {
		if err := validateVersion(value); err == nil {
			t.Fatalf("expected error for %q", value)
		}
	}
}

func TestModesPreservedOnLinux(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX mode bits differ on Windows")
	}
	payload := testArchive(t)
	root := t.TempDir()
	archivePath := filepath.Join(root, "runner.tar.gz")
	if err := os.WriteFile(archivePath, payload, 0o600); err != nil {
		t.Fatal(err)
	}
	destination := filepath.Join(root, "out")
	if err := os.Mkdir(destination, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := extractTarGz(archivePath, destination); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(destination, "config.sh"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm()&0o100 == 0 {
		t.Fatalf("config.sh is not executable: %o", info.Mode().Perm())
	}
}

func stringsOfLength(value string, length int) string {
	result := ""
	for len(result) < length {
		result += value
	}
	return result[:length]
}
