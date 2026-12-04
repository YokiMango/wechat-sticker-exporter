package sticker

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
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
