package logic

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// normalizeExportFormat 归一化并校验导出格式，返回规范格式与扩展名。
func normalizeExportFormat(raw string) (format, ext string, err error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "zip":
		return "zip", ".zip", nil
	case "tar":
		return "tar", ".tar", nil
	case "tar.gz", "tgz":
		return "tar.gz", ".tar.gz", nil
	default:
		return "", "", fmt.Errorf("%w: unsupported export format %q (supported: zip, tar, tar.gz)", ErrInvalidArgument, raw)
	}
}

// createExportArchive 将 srcDir 下所有文件按相对路径打包为 zip/tar/tar.gz。
func createExportArchive(format, srcDir, destFile string) error {
	format, _, err := normalizeExportFormat(format)
	if err != nil {
		return err
	}
	switch format {
	case "zip":
		return writeZipArchive(srcDir, destFile)
	case "tar":
		return writeTarArchive(srcDir, destFile, false)
	default:
		return writeTarArchive(srcDir, destFile, true)
	}
}

func writeZipArchive(srcDir, destFile string) error {
	out, err := os.Create(destFile)
	if err != nil {
		return fmt.Errorf("create zip archive: %w", err)
	}
	zw := zip.NewWriter(out)
	walkErr := filepath.Walk(srcDir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(srcDir, path)
		if err != nil {
			return err
		}
		header, err := zip.FileInfoHeader(info)
		if err != nil {
			return err
		}
		header.Name = filepath.ToSlash(rel)
		header.Method = zip.Deflate
		w, err := zw.CreateHeader(header)
		if err != nil {
			return err
		}
		in, err := os.Open(path)
		if err != nil {
			return err
		}
		_, copyErr := io.Copy(w, in)
		closeErr := in.Close()
		if copyErr != nil {
			return copyErr
		}
		return closeErr
	})
	closeErr := zw.Close()
	fileCloseErr := out.Close()
	if walkErr != nil {
		_ = os.Remove(destFile)
		return fmt.Errorf("zip archive: %w", walkErr)
	}
	if closeErr != nil {
		_ = os.Remove(destFile)
		return fmt.Errorf("close zip archive: %w", closeErr)
	}
	if fileCloseErr != nil {
		_ = os.Remove(destFile)
		return fmt.Errorf("close zip file: %w", fileCloseErr)
	}
	return nil
}

func writeTarArchive(srcDir, destFile string, compress bool) error {
	out, err := os.Create(destFile)
	if err != nil {
		return fmt.Errorf("create tar archive: %w", err)
	}
	var target io.Writer = out
	var gz *gzip.Writer
	if compress {
		gz = gzip.NewWriter(out)
		target = gz
	}
	tw := tar.NewWriter(target)
	walkErr := filepath.Walk(srcDir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(srcDir, path)
		if err != nil {
			return err
		}
		header, err := tar.FileInfoHeader(info, "")
		if err != nil {
			return err
		}
		header.Name = filepath.ToSlash(rel)
		if err := tw.WriteHeader(header); err != nil {
			return err
		}
		in, err := os.Open(path)
		if err != nil {
			return err
		}
		_, copyErr := io.Copy(tw, in)
		closeErr := in.Close()
		if copyErr != nil {
			return copyErr
		}
		return closeErr
	})
	tarCloseErr := tw.Close()
	var gzCloseErr error
	if gz != nil {
		gzCloseErr = gz.Close()
	}
	outCloseErr := out.Close()
	if walkErr != nil || tarCloseErr != nil || gzCloseErr != nil || outCloseErr != nil {
		_ = os.Remove(destFile)
		if walkErr != nil {
			return fmt.Errorf("tar archive: %w", walkErr)
		}
		if tarCloseErr != nil {
			return fmt.Errorf("close tar archive: %w", tarCloseErr)
		}
		if gzCloseErr != nil {
			return fmt.Errorf("close gzip archive: %w", gzCloseErr)
		}
		return fmt.Errorf("close archive file: %w", outCloseErr)
	}
	return nil
}

// copyFileAtomic 复制普通文件到目标路径（写临时文件后 rename，避免半截文件）。
func copyFileAtomic(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0750); err != nil {
		return err
	}
	tmp := dst + ".tmp"
	if _, _, err := copyFileAndHash(src, tmp); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}
