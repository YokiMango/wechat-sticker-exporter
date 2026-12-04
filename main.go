package main

import (
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"golang.org/x/exp/slices"

	"github.com/fanaticscripter/wechat-sticker-exporter/sticker"
	log "github.com/sirupsen/logrus"
)

var filenamePattern = regexp.MustCompile(`^([0-9a-f]+)\.[0-9a-z]+$`)

type options struct {
	dataDir   string
	wxid      string
	dbKey     string
	outDir    string
	groupSize int
	urlsFile  string
	writeURLs string
	noSkip    bool
	listAccts bool
}

func main() {
	log.SetFormatter(&log.TextFormatter{})
	opts := parseFlags()

	if opts.listAccts {
		root := opts.dataDir
		if root == "" {
			root = default4xRoot()
		}
		accounts, err := sticker.FindAccounts4x(root)
		if err != nil {
			log.Fatal(err)
		}
		if len(accounts) == 0 {
			fmt.Printf("未在 %s 找到微信 4.x 账号\n", root)
			return
		}
		fmt.Printf("微信 4.x 账号（数据目录 %s）：\n", root)
		for _, a := range accounts {
			fmt.Printf("  %s\t%s\n", a.Wxid, a.DB)
		}
		return
	}

	outDir := opts.outDir
	if outDir == "" {
		outDir = defaultOutDir()
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		log.Fatalf("failed to create output directory %q: %s", outDir, err)
	}
	existingIDs := loadExistingIDs(outDir)

	var stickers []sticker.Sticker
	var err error
	switch {
	case opts.urlsFile != "":
		stickers, err = sticker.ReadURLList(opts.urlsFile)
	case opts.dbKey != "":
		root := opts.dataDir
		if root == "" {
			root = default4xRoot()
		}
		stickers, err = sticker.ExtractStickerMetadataFromDB(root, opts.wxid, opts.dbKey)
		if err == nil && opts.writeURLs != "" {
			if writeErr := sticker.WriteURLList(opts.writeURLs, stickers); writeErr != nil {
				log.Errorf("failed to write URL list %q: %s", opts.writeURLs, writeErr)
			}
		}
	default:
		if opts.dataDir != "" {
			_ = os.Setenv("WECHAT_FILES_DIR", opts.dataDir)
		}
		stickers, err = sticker.ExtractStickerMetadata()
	}
	errored := false
	if err != nil {
		log.Error(err)
		errored = true
	}

	slices.SortFunc(stickers, func(s1, s2 sticker.Sticker) int {
		return s1.Mtime.Compare(s2.Mtime)
	})
	var newDownloads []sticker.Sticker
	var failures int
	for i, s := range stickers {
		if _, exists := existingIDs[s.ID]; exists && !opts.noSkip {
			log.Infof("sticker %s already downloaded", s.ID)
			continue
		}
		dir := outDir
		if opts.groupSize > 0 {
			dir = filepath.Join(outDir, groupDirName(i, opts.groupSize))
			if err := os.MkdirAll(dir, 0o755); err != nil {
				log.Errorf("failed to create group directory %q: %s", dir, err)
				failures++
				continue
			}
		}
		if s.URL != "" && s.EncryptedPath == "" {
			err = s.DownloadURLTo(dir)
		} else {
			err = s.DownloadTo(dir)
		}
		if err != nil {
			log.Error(err)
			failures++
		} else {
			newDownloads = append(newDownloads, s)
		}
	}
	if len(newDownloads) > 0 {
		fmt.Printf("downloaded %d new stickers:\n", len(newDownloads))
		for _, s := range newDownloads {
			fmt.Printf("%s\n", s.DownloadedPath)
		}
	} else {
		fmt.Println("no new stickers downloaded")
	}
	if failures > 0 {
		log.Errorf("failed to download %d sticker(s)", failures)
		errored = true
	}
	if errored {
		os.Exit(1)
	}
}

func parseFlags() options {
	var opts options
	flag.StringVar(&opts.dataDir, "data-dir", os.Getenv("WECHAT_FILES_DIR"), "微信数据目录；3.x 为 WeChat Files，4.x 为 xwechat_files")
	flag.StringVar(&opts.wxid, "wxid", os.Getenv("WECHAT_WXID"), "微信 4.x 账号目录名（wxid）")
	flag.StringVar(&opts.dbKey, "key", os.Getenv("WECHAT_EMOTICON_KEY"), "微信 4.x emoticon.db 的 64 位 hex key")
	flag.StringVar(&opts.outDir, "out-dir", os.Getenv("WECHAT_EXPORT_OUT_DIR"), "导出目录（默认：可执行文件同级 data）")
	flag.IntVar(&opts.groupSize, "group-size", 0, "每组图片数量，0 表示不分组（建议 50）")
	flag.StringVar(&opts.urlsFile, "urls-file", "", "从链接文件导入并下载（id<TAB>url 或每行一个 url）")
	flag.StringVar(&opts.writeURLs, "write-urls", "", "把提取到的表情链接写入指定文件")
	flag.BoolVar(&opts.noSkip, "no-skip", false, "即使文件已存在也重新下载")
	flag.BoolVar(&opts.listAccts, "list-accounts", false, "列出微信 4.x 数据目录中的账号并退出")
	flag.Parse()
	return opts
}

func defaultOutDir() string {
	exe, err := os.Executable()
	if err != nil {
		log.Fatalf("failed to determine executable path: %s", err)
	}
	root := "."
	if !strings.HasPrefix(exe, os.TempDir()) {
		root = filepath.Dir(exe)
	}
	return filepath.Join(root, "data")
}

func default4xRoot() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	for _, candidate := range []string{
		filepath.Join(home, "xwechat_files"),
		filepath.Join(home, "Documents", "xwechat_files"),
	} {
		if info, err := os.Stat(candidate); err == nil && info.IsDir() {
			return candidate
		}
	}
	return filepath.Join(home, "xwechat_files")
}

func loadExistingIDs(root string) map[string]struct{} {
	existing := make(map[string]struct{})
	_ = filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return nil
		}
		m := filenamePattern.FindStringSubmatch(entry.Name())
		if m != nil {
			existing[m[1]] = struct{}{}
		}
		return nil
	})
	return existing
}

func groupDirName(index, groupSize int) string {
	start := index/groupSize*groupSize + 1
	end := start + groupSize - 1
	return fmt.Sprintf("%d_%d", start, end)
}
