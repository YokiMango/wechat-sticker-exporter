package sticker

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/avast/retry-go"
	log "github.com/sirupsen/logrus"
)

var _client *http.Client

// Sticker 表示一条表情元数据。不同平台的文件来源不同，但下载/导出逻辑一致。
type Sticker struct {
	ID  string
	URL string
	// EncryptedPath 是表情在本地缓存中的原始路径。
	// macOS 上用于读取 mtime；Windows 上直接作为导出源。
	EncryptedPath string
	// DownloadedPath 是成功调用 DownloadTo() 后写入的文件路径。
	DownloadedPath string
	// Ext 是已识别出的图片扩展名，例如 ".gif"、".png"。
	Ext   string
	Mtime time.Time
}

func init() {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DialContext = (&net.Dialer{Timeout: 5 * time.Second}).DialContext
	transport.TLSHandshakeTimeout = 5 * time.Second
	transport.ResponseHeaderTimeout = 5 * time.Second
	_client = &http.Client{
		Transport: transport,
		Timeout:   30 * time.Second,
	}
}

func httpGetWithRetries(url string, retries uint) (content []byte, err error) {
	err = retry.Do(
		func() error {
			content, err = httpGet(url)
			if err != nil {
				log.Warn(err)
			}
			return err
		},
		retry.Attempts(retries),
		retry.Delay(3*time.Second),
		retry.DelayType(retry.FixedDelay),
	)
	return
}

func httpGet(url string) (content []byte, err error) {
	resp, err := _client.Get(url)
	if err != nil {
		err = fmt.Errorf("GET %s: %w", url, err)
		return
	}
	defer resp.Body.Close()
	code := resp.StatusCode
	if code != 200 {
		err = fmt.Errorf("GET %s: HTTP %d", url, code)
		if code >= 400 && code < 500 {
			err = retry.Unrecoverable(err)
		}
		return
	}
	content, err = io.ReadAll(resp.Body)
	if err != nil {
		err = fmt.Errorf("GET %s: failed to read response body: %w", url, err)
	}
	return
}

var hexIDRegexp = regexp.MustCompile(`^[0-9a-f]+$`)

func detectImageExtFromBytes(data []byte) string {
	switch {
	case len(data) >= 6 && (string(data[:6]) == "GIF87a" || string(data[:6]) == "GIF89a"):
		return ".gif"
	case len(data) >= 8 && string(data[:8]) == "\x89PNG\r\n\x1a\n":
		return ".png"
	case len(data) >= 3 && data[0] == 0xff && data[1] == 0xd8 && data[2] == 0xff:
		return ".jpg"
	case len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP":
		return ".webp"
	case len(data) >= 2 && data[0] == 'B' && data[1] == 'M':
		return ".bmp"
	default:
		return ""
	}
}

// StickerFromURL 根据链接创建 Sticker。优先使用链接中的 m 参数作为 ID，
// 否则对链接本身取哈希，保证同一链接多次导出得到相同文件名。
func StickerFromURL(rawURL, id string) Sticker {
	if id == "" {
		id = idFromURL(rawURL)
	}
	return Sticker{ID: id, URL: rawURL}
}

// DownloadURLTo 下载链接对应的表情并写入目标目录。它会尝试 stodownload
// 的常见扩展名变体，并在必要时把 vweixinf 主机替换为 wxapp。
func (s *Sticker) DownloadURLTo(dir string) error {
	if s.ID == "" || s.URL == "" {
		return fmt.Errorf("Sticker.DownloadURLTo: ID 和 URL 均不能为空")
	}
	var content []byte
	var usedURL string
	var lastErr error
	for _, candidate := range downloadCandidates(s.URL) {
		content, lastErr = httpGetWithRetries(candidate, 2)
		if lastErr != nil {
			log.Warnf("sticker %s: %s", s.ID, lastErr)
			continue
		}
		usedURL = candidate
		break
	}
	if usedURL == "" {
		return fmt.Errorf("failed to download sticker %s from %q: %w", s.ID, s.URL, lastErr)
	}
	ext := detectImageExtFromBytes(content)
	if ext == "" {
		ext = extFromURL(usedURL)
	}
	if ext == "" {
		ext = ".gif"
	}
	dest := filepath.Join(dir, s.ID+ext)
	if err := atomicWriteFile(dest, content, 0o644); err != nil {
		return fmt.Errorf("failed to write sticker %s to %q: %w", s.ID, dest, err)
	}
	s.DownloadedPath = dest
	log.Infof("sticker %s: downloaded to %s", s.ID, dest)
	return nil
}

// WriteURLList 将表情链接导出为制表符分隔的 id<TAB>url 文本，便于后续离线导入。
func WriteURLList(path string, stickers []Sticker) error {
	var b strings.Builder
	for _, s := range stickers {
		if s.URL == "" {
			continue
		}
		id := s.ID
		if id == "" {
			id = idFromURL(s.URL)
		}
		b.WriteString(id)
		b.WriteByte('\t')
		b.WriteString(s.URL)
		b.WriteByte('\n')
	}
	return os.WriteFile(path, []byte(b.String()), 0o600)
}

// ReadURLList 读取 WriteURLList 生成的链接文件。
func ReadURLList(path string) ([]Sticker, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var stickers []Sticker
	seen := make(map[string]bool)
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.SplitN(line, "\t", 2)
		rawURL := strings.TrimSpace(parts[len(parts)-1])
		if !strings.HasPrefix(rawURL, "http://") && !strings.HasPrefix(rawURL, "https://") {
			continue
		}
		id := ""
		if len(parts) == 2 {
			id = strings.TrimSpace(parts[0])
		}
		s := StickerFromURL(rawURL, id)
		if seen[s.ID] {
			continue
		}
		seen[s.ID] = true
		stickers = append(stickers, s)
	}
	return stickers, nil
}

func downloadCandidates(rawURL string) []string {
	var out []string
	seen := make(map[string]bool)
	push := func(u string) {
		// vweixinf.tc.qq.com 的证书不含该域名，会稳定 TLS 失败；
		// wxapp.tc.qq.com 是等价备用域名，直接替换以省去每次重试的等待。
		if parsed, err := url.Parse(u); err == nil && parsed.Host == "vweixinf.tc.qq.com" {
			parsed.Host = "wxapp.tc.qq.com"
			u = parsed.String()
		}
		if !seen[u] {
			seen[u] = true
			out = append(out, u)
		}
	}
	push(rawURL)
	lower := strings.ToLower(rawURL)
	pos := strings.Index(lower, "/stodownload")
	if pos < 0 {
		return out
	}
	after := rawURL[pos:]
	q := strings.Index(after, "?")
	if q < 0 {
		return out
	}
	prefix := rawURL[:pos]
	tail := after[q+1:]
	for _, ext := range []string{"gif", "jpg", "png", "webp"} {
		push(prefix + "/stodownload." + ext + "?" + tail)
	}
	return out
}

func extFromURL(rawURL string) string {
	lower := strings.ToLower(rawURL)
	pos := strings.Index(lower, "/stodownload.")
	if pos < 0 {
		return ""
	}
	rest := rawURL[pos+len("/stodownload."):]
	if q := strings.Index(rest, "?"); q >= 0 {
		rest = rest[:q]
	}
	rest = strings.TrimSpace(strings.ToLower(rest))
	if rest == "" || len(rest) > 5 {
		return ""
	}
	for _, r := range rest {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') {
			return ""
		}
	}
	return "." + rest
}

func idFromURL(rawURL string) string {
	parsed, err := url.Parse(rawURL)
	if err == nil {
		if m := parsed.Query().Get("m"); m != "" {
			lower := strings.ToLower(m)
			if hexIDRegexp.MatchString(lower) {
				return lower
			}
		}
	}
	sum := sha256.Sum256([]byte(rawURL))
	return hex.EncodeToString(sum[:])
}

func atomicWriteFile(name string, data []byte, perm os.FileMode) error {
	tmpfile, err := os.CreateTemp(filepath.Dir(name), filepath.Base(name)+".*")
	if err != nil {
		return fmt.Errorf("failed to create tmp file %q: %w", name+".*", err)
	}
	tmppath := tmpfile.Name()
	defer func() { _ = os.Remove(tmppath) }()
	_, err = tmpfile.Write(data)
	if err != nil {
		return fmt.Errorf("failed to write to tmp file %q: %w", tmppath, err)
	}
	if err := tmpfile.Chmod(perm); err != nil {
		return fmt.Errorf("failed to chmod tmp file %q to %s: %w", tmppath, perm, err)
	}
	if err := tmpfile.Close(); err != nil {
		return fmt.Errorf("failed to close tmp file %q: %w", tmppath, err)
	}
	if err := os.Rename(tmppath, name); err != nil {
		return fmt.Errorf("failed to rename tmp file %q to %q: %w", tmppath, name, err)
	}
	return nil
}
