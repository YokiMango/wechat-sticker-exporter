//go:build windows

package sticker

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	log "github.com/sirupsen/logrus"
)

// WeChatFilesDirEnv 允许手动指定微信的 "WeChat Files" 根目录，
// 例如：WECHAT_FILES_DIR=D:\WeChat Files\wechat-sticker-exporter.exe
const WeChatFilesDirEnv = "WECHAT_FILES_DIR"

var hexIDPattern = regexp.MustCompile(`^[0-9a-f]+$`)

// ExtractStickerMetadata 扫描 Windows 微信的自定义表情缓存目录。
//
// 微信 3.x 把这些文件以原始 GIF/PNG/JPEG 格式存放在
// <WeChat Files>/<wxid>/FileStorage/CustomEmotion 下；本函数通过文件头识别格式，
// 并读取源文件的修改时间作为排序依据。微信 4.x 的加密表情无法直接识别，会被跳过。
func ExtractStickerMetadata() (stickers []Sticker, err error) {
	dirs, err := findCustomEmotionDirs()
	if err != nil {
		return nil, err
	}
	if len(dirs) == 0 {
		return nil, fmt.Errorf(
			"failed to find WeChat custom emotion directories; set %s to your WeChat Files directory",
			WeChatFilesDirEnv,
		)
	}

	var failures int
	seen := make(map[string]struct{})
	for _, dir := range dirs {
		log.Infof("scanning %s", dir)
		walkErr := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				log.Warnf("failed to access %q: %s", path, walkErr)
				return nil
			}
			if entry.IsDir() {
				return nil
			}
			info, statErr := entry.Info()
			if statErr != nil {
				log.Warnf("failed to stat %q: %s", path, statErr)
				return nil
			}
			ext, ok := detectImageExt(path)
			if !ok {
				log.Debugf("skipping non-image or encrypted file %q", path)
				return nil
			}
			id := makeStickerID(path)
			if _, exists := seen[id]; exists {
				log.Warnf("duplicate sticker id %s from %q, skipped", id, path)
				return nil
			}
			seen[id] = struct{}{}
			stickers = append(stickers, Sticker{
				ID:            id,
				URL:           "file:///" + filepath.ToSlash(path),
				EncryptedPath: path,
				Ext:           ext,
				Mtime:         info.ModTime(),
			})
			return nil
		})
		if walkErr != nil {
			log.Errorf("failed to walk %q: %s", dir, walkErr)
			failures++
		}
	}
	if failures > 0 {
		err = fmt.Errorf("failed to scan %d/%d custom emotion directories", failures, len(dirs))
	}
	return
}

// DownloadTo 把本地微信表情缓存复制到目标目录，并保留原始修改时间。
func (s *Sticker) DownloadTo(dir string) error {
	if s.ID == "" {
		return fmt.Errorf("Sticker.DownloadTo: Sticker.ID cannot be empty")
	}
	if s.EncryptedPath == "" {
		return fmt.Errorf("Sticker.DownloadTo: Sticker.EncryptedPath cannot be empty")
	}
	content, err := os.ReadFile(s.EncryptedPath)
	if err != nil {
		return fmt.Errorf("failed to read sticker %s from %q: %w", s.ID, s.EncryptedPath, err)
	}
	ext := s.Ext
	if ext == "" {
		var ok bool
		ext, ok = detectImageExtFromBytes(content)
		if !ok {
			return fmt.Errorf("sticker %s: unrecognized image format in %q", s.ID, s.EncryptedPath)
		}
	}
	dest := filepath.Join(dir, s.ID+ext)
	if err := atomicWriteFile(dest, content, 0o644); err != nil {
		return fmt.Errorf("failed to export sticker %s to %q: %w", s.ID, dest, err)
	}
	if s.Mtime.IsZero() {
		log.Warnf("sticker %s: cannot determine mtime, setting mtime to posix epoch 0", s.ID)
	}
	if err := os.Chtimes(dest, s.Mtime, s.Mtime); err != nil {
		log.Errorf("sticker %s: failed to set mtime to %s: %s", s.ID, s.Mtime, err)
	}
	s.DownloadedPath = dest
	log.Infof("sticker %s: exported to %s", s.ID, dest)
	return nil
}

func findCustomEmotionDirs() ([]string, error) {
	var roots []string
	if configured := strings.TrimSpace(os.Getenv(WeChatFilesDirEnv)); configured != "" {
		base := strings.ToLower(filepath.Base(filepath.Clean(configured)))
		if strings.Contains(base, "customemotion") {
			roots = append(roots, configured)
			// 直接指定了表情目录，不再把它当作 WeChat Files 根目录展开。
			patterns := []string{"."}
			return collectDirs(roots, patterns)
		}
		roots = append(roots, configured)
	} else {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, fmt.Errorf("failed to get user home dir: %w", err)
		}
		roots = append(roots,
			filepath.Join(home, "Documents", "WeChat Files"),
			filepath.Join(home, "OneDrive", "Documents", "WeChat Files"),
		)
	}

	patterns := []string{
		"*/FileStorage/CustomEmotion",
		"*/FileStorage/CustomEmotions",
		"*/FileStorage/Emotion/CustomEmotion",
		"*/FileStorage/Emotion/customemotion",
		"*/FileStorage/Emotion/customEmotion",
	}
	return collectDirs(roots, patterns)
}

func collectDirs(roots, patterns []string) ([]string, error) {
	var dirs []string
	seen := make(map[string]struct{})
	for _, root := range roots {
		for _, pattern := range patterns {
			matches, _ := filepath.Glob(filepath.Join(root, pattern))
			for _, match := range matches {
				info, err := os.Stat(match)
				if err != nil || !info.IsDir() {
					continue
				}
				key := strings.ToLower(filepath.Clean(match))
				if _, exists := seen[key]; exists {
					continue
				}
				seen[key] = struct{}{}
				dirs = append(dirs, match)
			}
		}
	}
	return dirs, nil
}

func makeStickerID(path string) string {
	base := strings.ToLower(strings.TrimSuffix(filepath.Base(path), filepath.Ext(path)))
	if hexIDPattern.MatchString(base) {
		return base
	}
	sum := sha256.Sum256([]byte(filepath.ToSlash(path)))
	return hex.EncodeToString(sum[:])
}

func detectImageExt(path string) (string, bool) {
	file, err := os.Open(path)
	if err != nil {
		return "", false
	}
	defer file.Close()
	buf := make([]byte, 12)
	n, err := file.Read(buf)
	if err != nil && n == 0 {
		return "", false
	}
	return detectImageExtFromBytes(buf[:n])
}

func detectImageExtFromBytes(data []byte) (string, bool) {
	switch {
	case len(data) >= 6 && (string(data[:6]) == "GIF87a" || string(data[:6]) == "GIF89a"):
		return ".gif", true
	case len(data) >= 8 && string(data[:8]) == "\x89PNG\r\n\x1a\n":
		return ".png", true
	case len(data) >= 3 && data[0] == 0xff && data[1] == 0xd8 && data[2] == 0xff:
		return ".jpg", true
	case len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP":
		return ".webp", true
	case len(data) >= 2 && data[0] == 'B' && data[1] == 'M':
		return ".bmp", true
	default:
		return "", false
	}
}
