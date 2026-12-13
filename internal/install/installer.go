// Package install downloads, extracts, and hard-links Actions runner files.
package install

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Installer manages the shared immutable runner package.
type Installer struct {
	Root        string
	Version     string
	DownloadURL string
	SHA256      string
	HTTPClient  *http.Client
	Out         io.Writer
}

// PackageDir returns the shared package directory for the configured version.
func (i *Installer) PackageDir() string {
	return filepath.Join(i.Root, "packages", "actions-runner-"+i.Version)
}

// Ensure downloads and extracts the runner package once, then reuses it.
func (i *Installer) Ensure(ctx context.Context) (string, error) {
	if err := validateVersion(i.Version); err != nil {
		return "", err
	}
	packageDir := i.PackageDir()
	if completePackage(packageDir) {
		return packageDir, nil
	}
	if _, err := os.Stat(packageDir); err == nil {
		fmt.Fprintf(i.Out, "removing incomplete runner package %s\n", packageDir)
		if err := os.RemoveAll(packageDir); err != nil {
			return "", fmt.Errorf("remove incomplete runner package: %w", err)
		}
	} else if !os.IsNotExist(err) {
		return "", fmt.Errorf("inspect runner package: %w", err)
	}

	packagesDir := filepath.Dir(packageDir)
	cacheDir := filepath.Join(i.Root, "cache", i.Version)
	if err := os.MkdirAll(packagesDir, 0o700); err != nil {
		return "", fmt.Errorf("create package directory: %w", err)
	}
	if err := os.MkdirAll(cacheDir, 0o700); err != nil {
		return "", fmt.Errorf("create cache directory: %w", err)
	}
	archivePath, err := i.download(ctx, cacheDir)
	if err != nil {
		return "", err
	}

	staging, err := os.MkdirTemp(packagesDir, ".extract-")
	if err != nil {
		return "", fmt.Errorf("create extraction directory: %w", err)
	}
	defer os.RemoveAll(staging)
	if err := extractTarGz(archivePath, staging); err != nil {
		return "", err
	}
	for _, required := range []string{"config.sh", "run.sh", filepath.Join("bin", "Runner.Listener")} {
		info, err := os.Stat(filepath.Join(staging, required))
		if err != nil || info.IsDir() {
			return "", fmt.Errorf("runner archive is missing %s", required)
		}
	}
	marker := fmt.Sprintf("version=%s\nurl=%s\n", i.Version, i.DownloadURL)
	if err := os.WriteFile(filepath.Join(staging, ".ghrd-complete"), []byte(marker), 0o600); err != nil {
		return "", fmt.Errorf("write package marker: %w", err)
	}
	if err := os.Rename(staging, packageDir); err != nil {
		return "", fmt.Errorf("install runner package: %w", err)
	}
	return packageDir, nil
}

func (i *Installer) download(ctx context.Context, cacheDir string) (string, error) {
	name := filepath.Base(urlPath(i.DownloadURL))
	if name == "" || name == "." || name == "/" {
		name = "actions-runner-" + i.Version + ".tar.gz"
	}
	archivePath := filepath.Join(cacheDir, name)
	if info, err := os.Stat(archivePath); err == nil && info.Mode().IsRegular() && info.Size() > 0 {
		if i.SHA256 == "" || fileSHA256(archivePath) == strings.ToLower(i.SHA256) {
			fmt.Fprintf(i.Out, "using cached runner package %s\n", archivePath)
			return archivePath, nil
		}
		if err := os.Remove(archivePath); err != nil {
			return "", fmt.Errorf("remove bad cached runner package: %w", err)
		}
	}

	client := i.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Minute}
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, i.DownloadURL, nil)
	if err != nil {
		return "", fmt.Errorf("create runner download request: %w", err)
	}
	request.Header.Set("User-Agent", "ghrd")
	response, err := client.Do(request)
	if err != nil {
		return "", fmt.Errorf("download runner package: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download runner package: HTTP %d", response.StatusCode)
	}

	tmp, err := os.CreateTemp(cacheDir, ".download-*.part")
	if err != nil {
		return "", fmt.Errorf("create download file: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	hasher := sha256.New()
	if _, err := io.Copy(io.MultiWriter(tmp, hasher), response.Body); err != nil {
		cleanup()
		return "", fmt.Errorf("write runner archive: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return "", fmt.Errorf("sync runner archive: %w", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return "", fmt.Errorf("close runner archive: %w", err)
	}
	actual := hex.EncodeToString(hasher.Sum(nil))
	if i.SHA256 != "" && actual != strings.ToLower(i.SHA256) {
		_ = os.Remove(tmpName)
		return "", fmt.Errorf("runner archive checksum mismatch: got %s", actual)
	}
	if err := os.Chmod(tmpName, 0o600); err != nil {
		_ = os.Remove(tmpName)
		return "", fmt.Errorf("set runner archive permissions: %w", err)
	}
	if err := os.Rename(tmpName, archivePath); err != nil {
		_ = os.Remove(tmpName)
		return "", fmt.Errorf("store runner archive: %w", err)
	}
	fmt.Fprintf(i.Out, "downloaded runner package %s\n", archivePath)
	return archivePath, nil
}

func completePackage(dir string) bool {
	raw, err := os.ReadFile(filepath.Join(dir, ".ghrd-complete"))
	if err != nil {
		return false
	}
	if !strings.Contains(string(raw), "version=") {
		return false
	}
	info, err := os.Stat(filepath.Join(dir, "config.sh"))
	if err != nil || info.IsDir() {
		return false
	}
	info, err = os.Stat(filepath.Join(dir, "bin", "Runner.Listener"))
	return err == nil && !info.IsDir()
}

// LinkTree clones the shared package into an instance using hard links.
// Files that cannot be hard-linked (for example across filesystems) are copied.
func LinkTree(source, target string) error {
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		return fmt.Errorf("create runner parent directory: %w", err)
	}
	if err := os.Mkdir(target, 0o700); err != nil {
		return fmt.Errorf("create runner directory: %w", err)
	}
	err := filepath.WalkDir(source, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		relative, err := filepath.Rel(source, path)
		if err != nil {
			return err
		}
		if relative == "." {
			return nil
		}
		if relative == ".ghrd-complete" {
			return nil
		}
		destination := filepath.Join(target, relative)
		info, err := entry.Info()
		if err != nil {
			return err
		}
		switch {
		case entry.IsDir():
			return os.MkdirAll(destination, info.Mode().Perm())
		case entry.Type()&os.ModeSymlink != 0:
			link, err := os.Readlink(path)
			if err != nil {
				return err
			}
			return os.Symlink(link, destination)
		case entry.Type().IsRegular():
			if err := os.MkdirAll(filepath.Dir(destination), 0o700); err != nil {
				return err
			}
			if err := os.Link(path, destination); err == nil {
				return nil
			}
			return copyFile(path, destination, info.Mode().Perm())
		default:
			return fmt.Errorf("unsupported file type in runner package: %s", relative)
		}
	})
	if err != nil {
		_ = os.RemoveAll(target)
		return fmt.Errorf("link runner package: %w", err)
	}
	return nil
}

func copyFile(source, destination string, mode os.FileMode) error {
	input, err := os.Open(source)
	if err != nil {
		return err
	}
	defer input.Close()
	output, err := os.OpenFile(destination, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	cleanup := func() {
		_ = output.Close()
		_ = os.Remove(destination)
	}
	if _, err := io.Copy(output, input); err != nil {
		cleanup()
		return err
	}
	if err := output.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := output.Close(); err != nil {
		_ = os.Remove(destination)
		return err
	}
	return nil
}

func extractTarGz(archivePath, destination string) error {
	file, err := os.Open(archivePath)
	if err != nil {
		return fmt.Errorf("open runner archive: %w", err)
	}
	defer file.Close()
	gzipReader, err := gzip.NewReader(file)
	if err != nil {
		return fmt.Errorf("read runner gzip stream: %w", err)
	}
	defer gzipReader.Close()
	reader := tar.NewReader(gzipReader)
	for {
		header, err := reader.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("read runner tar stream: %w", err)
		}
		relative, err := safeArchivePath(header.Name)
		if err != nil {
			return err
		}
		if relative == "" {
			continue
		}
		target := filepath.Join(destination, relative)
		if err := ensureWithin(destination, target); err != nil {
			return err
		}
		mode := os.FileMode(header.Mode).Perm()
		switch header.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, mode|0o700); err != nil {
				return fmt.Errorf("create package directory %s: %w", relative, err)
			}
		case tar.TypeReg, tar.TypeRegA:
			if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
				return err
			}
			output, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
			if err != nil {
				return fmt.Errorf("create package file %s: %w", relative, err)
			}
			_, copyErr := io.Copy(output, reader)
			closeErr := output.Close()
			if copyErr != nil {
				return fmt.Errorf("extract package file %s: %w", relative, copyErr)
			}
			if closeErr != nil {
				return closeErr
			}
		case tar.TypeSymlink:
			if filepath.IsAbs(header.Linkname) || strings.HasPrefix(header.Linkname, "/") || strings.HasPrefix(header.Linkname, "\\\\") {
				return fmt.Errorf("runner archive contains absolute symlink %s", relative)
			}
			linkTarget := filepath.Join(filepath.Dir(target), filepath.FromSlash(header.Linkname))
			if err := ensureWithin(destination, linkTarget); err != nil {
				return fmt.Errorf("runner archive symlink escapes package: %s", relative)
			}
			if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
				return err
			}
			if err := os.Symlink(filepath.FromSlash(header.Linkname), target); err != nil {
				return fmt.Errorf("create package symlink %s: %w", relative, err)
			}
		case tar.TypeLink:
			linkRelative, err := safeArchivePath(header.Linkname)
			if err != nil {
				return err
			}
			linkTarget := filepath.Join(destination, linkRelative)
			if err := ensureWithin(destination, linkTarget); err != nil {
				return err
			}
			if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
				return err
			}
			if err := os.Link(linkTarget, target); err != nil {
				return fmt.Errorf("create package hard link %s: %w", relative, err)
			}
		case tar.TypeXGlobalHeader:
			continue
		default:
			return fmt.Errorf("runner archive contains unsupported entry %s", relative)
		}
	}
}

func safeArchivePath(name string) (string, error) {
	name = strings.TrimSpace(strings.ReplaceAll(name, "\\", "/"))
	if name == "" || name == "." {
		return "", nil
	}
	if strings.ContainsRune(name, 0) || strings.HasPrefix(name, "/") {
		return "", fmt.Errorf("runner archive contains invalid path %q", name)
	}
	cleaned := filepath.Clean(filepath.FromSlash(name))
	if cleaned == "." {
		return "", nil
	}
	if cleaned == ".." || strings.HasPrefix(cleaned, ".."+string(filepath.Separator)) || filepath.IsAbs(cleaned) {
		return "", fmt.Errorf("runner archive path escapes destination: %q", name)
	}
	return cleaned, nil
}

func ensureWithin(root, target string) error {
	relative, err := filepath.Rel(root, target)
	if err != nil {
		return err
	}
	if relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) || filepath.IsAbs(relative) {
		return fmt.Errorf("path %s escapes %s", target, root)
	}
	return nil
}

func validateVersion(version string) error {
	if version == "" || strings.ContainsAny(version, "/\\") || strings.Contains(version, "..") || version == "." {
		return fmt.Errorf("invalid runner version %q", version)
	}
	return nil
}

func fileSHA256(path string) string {
	file, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer file.Close()
	hasher := sha256.New()
	if _, err := io.Copy(hasher, file); err != nil {
		return ""
	}
	return hex.EncodeToString(hasher.Sum(nil))
}

func urlPath(raw string) string {
	parsed, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return parsed.Path
}
