package main

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"time"
)

const (
	tectonicVersion     = "0.17.0"
	tectonicRelease     = "https://github.com/tectonic-typesetting/tectonic/releases/download/tectonic%400.17.0/tectonic-0.17.0-"
	tectonicBinaryLimit = 128 * 1024 * 1024
)

type tectonicAsset struct {
	suffix string
	size   int64
	hash   string
}

var tectonicAssets = map[string]tectonicAsset{
	"darwin/arm64":  {"aarch64-apple-darwin.tar.gz", 21704674, "a3f1cac7c5678f01661a92212f58480ae3b0634115d880dbc59e2953ded45667"},
	"linux/arm64":   {"aarch64-unknown-linux-musl.tar.gz", 9926834, "b10954a95404f3ab2328d2fa59a5ebab8e657f893fab096f98be8db7c0c979b8"},
	"darwin/amd64":  {"x86_64-apple-darwin.tar.gz", 21790177, "7c90ef5b6ddb1eb1937e4337add5237b79338e4b9676459fa91187d24d6cdf80"},
	"windows/amd64": {"x86_64-pc-windows-msvc.zip", 21060223, "f61ce51f0b0ade1015b7de7ef368541c5424e9756ecbd0d7af97d6d48030845f"},
	"linux/amd64":   {"x86_64-unknown-linux-musl.tar.gz", 10151914, "8533d07f9ccbd7a65824b9e0459041bca34af1eb33daba48f59215593753a3b7"},
}

func tectonicAssetForPlatform() *tectonicAsset {
	asset, present := tectonicAssets[runtime.GOOS+"/"+runtime.GOARCH]
	if !present {
		return nil
	}
	return &asset
}

func tectonicBinary() string {
	if runtime.GOOS == "windows" {
		return "tectonic.exe"
	}
	return "tectonic"
}

func tectonicFolder() (string, error) {
	folder, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(folder, "RemoteTerminal", "tools", "tectonic", tectonicVersion), nil
}

func installedTectonic() (string, error) {
	folder, err := tectonicFolder()
	if err != nil {
		return "", err
	}
	filename := filepath.Join(folder, tectonicBinary())
	info, err := os.Lstat(filename)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || runtime.GOOS != "windows" && info.Mode().Perm()&0111 == 0 {
		return "", errors.New(L("Tectonic terpasang tidak valid", "invalid Tectonic installation"))
	}
	return filename, nil
}

type texInstallProgress struct {
	Done  int64  `json:"done"`
	Total int64  `json:"total"`
	Stage string `json:"stage"`
}

func (a *App) InstallTex() error {
	asset := tectonicAssetForPlatform()
	if asset == nil {
		return errors.New(L("Tectonic tidak tersedia untuk platform ini", "Tectonic unavailable for this platform"))
	}
	folder, err := tectonicFolder()
	if err != nil {
		return fmt.Errorf(L("gagal menemukan folder Tectonic: %w", "find Tectonic folder: %w"), err)
	}
	ctx, finish, err := a.tex.register("install", 5*time.Minute)
	if err != nil {
		return err
	}
	defer finish()
	if err := installTectonic(ctx, folder, *asset, func(progress texInstallProgress) {
		a.emit("tex:install", progress)
	}); err != nil {
		return fmt.Errorf(L("gagal memasang Tectonic: %w", "install Tectonic: %w"), err)
	}
	return nil
}

func installTectonic(ctx context.Context, folder string, asset tectonicAsset, progress func(texInstallProgress)) error {
	if err := os.MkdirAll(folder, 0700); err != nil {
		return err
	}
	archive, err := os.CreateTemp(folder, ".download-*")
	if err != nil {
		return err
	}
	defer os.Remove(archive.Name())
	defer archive.Close()
	if err := downloadTectonic(ctx, archive, asset, progress); err != nil {
		return err
	}
	progress(texInstallProgress{asset.size, asset.size, "extract"})
	binary, err := os.CreateTemp(folder, ".binary-*")
	if err != nil {
		return err
	}
	defer os.Remove(binary.Name())
	defer binary.Close()
	if err := unpackTectonic(ctx, archive, asset.size, tectonicBinary(), binary); err != nil {
		return err
	}
	if err := binary.Chmod(0700); err != nil {
		return err
	}
	if err := binary.Close(); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := os.Rename(binary.Name(), filepath.Join(folder, tectonicBinary())); err != nil {
		return err
	}
	progress(texInstallProgress{asset.size, asset.size, "done"})
	return nil
}

func downloadTectonic(ctx context.Context, archive io.Writer, asset tectonicAsset, progress func(texInstallProgress)) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, tectonicRelease+asset.suffix, nil)
	if err != nil {
		return err
	}
	client := &http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 || req.URL.Scheme != "https" || req.URL.User != nil {
			return http.ErrUseLastResponse
		}
		switch req.URL.Host {
		case "github.com", "release-assets.githubusercontent.com", "objects.githubusercontent.com":
			return nil
		default:
			return http.ErrUseLastResponse
		}
	}}
	response, err := client.Do(request)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New(L("GitHub tidak dapat dijangkau. Periksa koneksi internet.", "GitHub is unreachable. Check your internet connection."))
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf(L("unduhan GitHub gagal (HTTP %d)", "GitHub download failed (HTTP %d)"), response.StatusCode)
	}
	checksum := sha256.New()
	reader := &tectonicDownload{Reader: response.Body, total: asset.size, progress: progress}
	progress(texInstallProgress{0, asset.size, "download"})
	size, err := io.Copy(io.MultiWriter(archive, checksum), io.LimitReader(reader, asset.size+1))
	if err != nil {
		return fmt.Errorf(L("gagal membaca unduhan: %w", "read download: %w"), err)
	}
	if size != asset.size || fmt.Sprintf("%x", checksum.Sum(nil)) != asset.hash {
		return errors.New(L("ukuran atau checksum Tectonic salah", "Tectonic size or checksum mismatch"))
	}
	return nil
}

type tectonicDownload struct {
	io.Reader
	total, done int64
	last        time.Time
	progress    func(texInstallProgress)
}

func (d *tectonicDownload) Read(p []byte) (int, error) {
	n, err := d.Reader.Read(p)
	d.done += int64(n)
	if time.Since(d.last) >= 100*time.Millisecond || d.done == d.total {
		d.progress(texInstallProgress{min(d.done, d.total), d.total, "download"})
		d.last = time.Now()
	}
	return n, err
}

func unpackTectonic(ctx context.Context, archive *os.File, size int64, name string, binary io.Writer) error {
	if name == "tectonic.exe" {
		reader, err := zip.NewReader(archive, size)
		if err != nil {
			return err
		}
		for _, entry := range reader.File {
			if entry.Name != name || !entry.Mode().IsRegular() || entry.UncompressedSize64 > tectonicBinaryLimit {
				continue
			}
			source, err := entry.Open()
			if err != nil {
				return err
			}
			defer source.Close()
			return copyTectonic(ctx, binary, source)
		}
	} else {
		if _, err := archive.Seek(0, io.SeekStart); err != nil {
			return err
		}
		source, err := gzip.NewReader(archive)
		if err != nil {
			return err
		}
		defer source.Close()
		reader := tar.NewReader(io.LimitReader(texContextReader{ctx, source}, tectonicBinaryLimit))
		for {
			entry, err := reader.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				return err
			}
			if (entry.Name == name || entry.Name == "./"+name) && entry.FileInfo().Mode().IsRegular() && entry.Size <= tectonicBinaryLimit {
				return copyTectonic(ctx, binary, reader)
			}
		}
	}
	return errors.New(L("arsip Tectonic tidak berisi program yang diperlukan", "Tectonic archive is missing the expected executable"))
}

type texContextReader struct {
	ctx context.Context
	io.Reader
}

func (r texContextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(p)
}

func copyTectonic(ctx context.Context, binary io.Writer, source io.Reader) error {
	size, err := io.Copy(binary, io.LimitReader(texContextReader{ctx, source}, tectonicBinaryLimit+1))
	if err != nil {
		return err
	}
	if size == 0 || size > tectonicBinaryLimit {
		return errors.New(L("ukuran program Tectonic tidak valid", "invalid Tectonic executable size"))
	}
	return nil
}
