package sticker

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/sha512"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	log "github.com/sirupsen/logrus"
	_ "modernc.org/sqlite"
)

const (
	dbPageSize   = 4096
	dbSaltSize   = 16
	dbReserve    = 80 // IV(16) + HMAC-SHA512(64)，已是 AES 块大小(16)的整数倍
	dbIVSize     = 16
	dbHMACSize   = 64
	dbPBKDF2Iter = 256000
)

// Account4x 表示微信 4.x 数据目录中的一个账号。
type Account4x struct {
	Wxid string
	DB   string
}

// FindAccounts4x 在 xwechat_files 目录下查找含有 emoticon.db 的账号。
func FindAccounts4x(root string) ([]Account4x, error) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, fmt.Errorf("读取微信数据目录 %q 失败: %w", root, err)
	}
	ignore := map[string]bool{
		"all_users": true, "Backup": true, "WMPF": true,
		"AppletCaches": true, "Update": true,
	}
	var accounts []Account4x
	for _, entry := range entries {
		name := entry.Name()
		if !entry.IsDir() || ignore[name] || strings.HasPrefix(name, ".") {
			continue
		}
		db := filepath.Join(root, name, "db_storage", "emoticon", "emoticon.db")
		if info, err := os.Stat(db); err == nil && !info.IsDir() {
			accounts = append(accounts, Account4x{Wxid: name, DB: db})
		}
	}
	sort.Slice(accounts, func(i, j int) bool { return accounts[i].Wxid < accounts[j].Wxid })
	return accounts, nil
}

// ExtractStickerMetadataFromDB 用给定的 db key 解密微信 4.x 的 emoticon.db，
// 提取收藏表情的下载链接。key 为 64 位 hex 字符串，可由其他工具从微信进程中获取。
func ExtractStickerMetadataFromDB(root, wxid, keyHex string) ([]Sticker, error) {
	accounts, err := FindAccounts4x(root)
	if err != nil {
		return nil, err
	}
	if len(accounts) == 0 {
		return nil, fmt.Errorf("在 %q 下未找到含 emoticon.db 的账号", root)
	}
	var account Account4x
	if wxid != "" {
		found := false
		for _, a := range accounts {
			if a.Wxid == wxid {
				account, found = a, true
				break
			}
		}
		if !found {
			return nil, fmt.Errorf("未找到 wxid %q；可用账号: %s", wxid, accountNames(accounts))
		}
	} else {
		account = accounts[0]
		if len(accounts) > 1 {
			log.Warnf("发现 %d 个账号，默认使用 %s（可用 -wxid 指定）", len(accounts), account.Wxid)
		}
	}

	decrypted, err := decryptEmoticonDB(account.DB, keyHex)
	if err != nil {
		return nil, fmt.Errorf("解密 %q 失败: %w", account.DB, err)
	}

	tmp, err := os.CreateTemp("", "wechat-emoticon-*.db")
	if err != nil {
		return nil, fmt.Errorf("创建临时数据库失败: %w", err)
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if _, err := tmp.Write(decrypted); err != nil {
		tmp.Close()
		return nil, fmt.Errorf("写入临时数据库失败: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return nil, err
	}

	db, err := sql.Open("sqlite", tmpPath)
	if err != nil {
		return nil, fmt.Errorf("打开解密后的数据库失败: %w", err)
	}
	defer db.Close()

	var mtime time.Time
	if info, err := os.Stat(account.DB); err == nil {
		mtime = info.ModTime()
	}

	queries := []string{
		`SELECT o.md5, n.thumb_url, n.tp_url, n.cdn_url, n.extern_url, n.encrypt_url
		 FROM kFavEmoticonOrderTable o LEFT JOIN kNonStoreEmoticonTable n ON o.md5 = n.md5
		 ORDER BY o.rowid`,
		`SELECT o.md5, n.thumb_url, n.tp_url, n.cdn_url, n.extern_url, n.encrypt_url
		 FROM kCustomEmoticonOrderTable o LEFT JOIN kNonStoreEmoticonTable n ON o.md5 = n.md5
		 ORDER BY o.rowid`,
		`SELECT md5, thumb_url, tp_url, cdn_url, extern_url, encrypt_url FROM kNonStoreEmoticonTable`,
	}

	var stickers []Sticker
	seen := make(map[string]bool)
	for i, query := range queries {
		rows, err := db.Query(query)
		if err != nil {
			log.Warnf("查询候选表 %d 失败: %s", i+1, err)
			continue
		}
		count := 0
		for rows.Next() {
			var md5 string
			var thumb, tp, cdn, externURL, encryptURL sql.NullString
			if err := rows.Scan(&md5, &thumb, &tp, &cdn, &externURL, &encryptURL); err != nil {
				continue
			}
			md5 = strings.ToLower(strings.TrimSpace(md5))
			if md5 == "" || seen[md5] {
				continue
			}
			best := bestEmoticonURL([]sql.NullString{cdn, tp, thumb, externURL, encryptURL})
			if best == "" {
				continue
			}
			seen[md5] = true
			stickers = append(stickers, Sticker{ID: md5, URL: best, Mtime: mtime})
			count++
		}
		rows.Close()
		if count > 0 && i < 2 {
			break // 优先只导出收藏/自定义面板中的表情，避免混入全部缓存
		}
	}
	if len(stickers) == 0 {
		return nil, fmt.Errorf("未在 emoticon.db 中找到可用表情链接")
	}
	return stickers, nil
}

func accountNames(accounts []Account4x) string {
	names := make([]string, len(accounts))
	for i, a := range accounts {
		names[i] = a.Wxid
	}
	return strings.Join(names, ", ")
}

func decryptEmoticonDB(path, keyHex string) ([]byte, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if strings.HasPrefix(string(raw[:min(len(raw), 16)]), "SQLite format 3") {
		return raw, nil
	}
	if len(raw) < dbPageSize || len(raw)%dbPageSize != 0 {
		return nil, fmt.Errorf("加密数据库大小非法: %d 字节", len(raw))
	}
	pass, err := hex.DecodeString(strings.TrimSpace(keyHex))
	if err != nil || len(pass) != 32 {
		return nil, fmt.Errorf("db key 必须是 64 位 hex 字符串")
	}
	salt := raw[:dbSaltSize]
	macSalt := make([]byte, dbSaltSize)
	for i, b := range salt {
		macSalt[i] = b ^ 0x3a
	}

	pages, err := decryptPages(raw, pass, salt, macSalt, true)
	if err != nil {
		pages, err = decryptPages(raw, pass, salt, macSalt, false)
	}
	if err != nil {
		return nil, err
	}
	if err := replayWAL(path, &pages, pass, salt, macSalt); err != nil {
		log.Warnf("跳过 WAL 重放: %s", err)
	}

	var out []byte
	for _, page := range pages {
		out = append(out, page...)
	}
	return out, nil
}

func decryptPages(raw, pass, salt, macSalt []byte, asPassphrase bool) ([][]byte, error) {
	var key []byte
	if asPassphrase {
		key = pbkdf2SHA512(pass, salt, dbPBKDF2Iter, 32)
	} else {
		key = append([]byte(nil), pass...)
	}
	macKey := pbkdf2SHA512(key, macSalt, 2, 32)
	total := len(raw) / dbPageSize
	pages := make([][]byte, total)
	for i := 0; i < total; i++ {
		page, err := decryptPage(raw[i*dbPageSize:(i+1)*dbPageSize], uint32(i+1), key, macKey)
		if err != nil {
			return nil, err
		}
		pages[i] = page
	}
	return pages, nil
}

func decryptPage(page []byte, pageNo uint32, key, macKey []byte) ([]byte, error) {
	if len(page) != dbPageSize {
		return nil, fmt.Errorf("页大小错误")
	}
	offset := 0
	if pageNo == 1 {
		offset = dbSaltSize
	}
	ivStart := dbPageSize - dbReserve
	ivEnd := ivStart + dbIVSize
	hmacEnd := ivEnd + dbHMACSize

	mac := hmac.New(sha512.New, macKey)
	mac.Write(page[offset:ivEnd])
	var no [4]byte
	binary.LittleEndian.PutUint32(no[:], pageNo)
	mac.Write(no[:])
	if !hmac.Equal(mac.Sum(nil), page[ivEnd:hmacEnd]) {
		return nil, fmt.Errorf("第 %d 页 HMAC 校验失败（key 可能不正确）", pageNo)
	}

	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	body := append([]byte(nil), page[offset:ivStart]...)
	cipher.NewCBCDecrypter(block, page[ivStart:ivEnd]).CryptBlocks(body, body)

	out := make([]byte, 0, dbPageSize)
	if pageNo == 1 {
		out = append(out, []byte("SQLite format 3\x00")...)
	}
	out = append(out, body...)
	out = append(out, page[ivStart:]...)
	return out, nil
}

type walTransaction struct {
	pages   []uint32
	offsets []int
	dbSize  uint32
}

func replayWAL(path string, pages *[][]byte, pass, salt, macSalt []byte) error {
	data, err := os.ReadFile(path + "-wal")
	if err != nil {
		return err
	}
	txs, ok := collectWALTransactions(data)
	if !ok {
		return fmt.Errorf("WAL 校验失败，忽略")
	}

	// 与主库一致：优先按 passphrase 派生，失败则按原始 key 派生。
	key := pbkdf2SHA512(pass, salt, dbPBKDF2Iter, 32)
	macKey := pbkdf2SHA512(key, macSalt, 2, 32)
	decoded, err := decodeWALPages(data, txs, key, macKey)
	if err != nil {
		key = append([]byte(nil), pass...)
		macKey = pbkdf2SHA512(key, macSalt, 2, 32)
		decoded, err = decodeWALPages(data, txs, key, macKey)
		if err != nil {
			return err
		}
	}

	for i, tx := range txs {
		target := int(tx.dbSize)
		if target > len(*pages) {
			*pages = append(*pages, make([][]byte, target-len(*pages))...)
		}
		for j, pageNo := range tx.pages {
			(*pages)[pageNo-1] = decoded[i][j]
		}
		if target < len(*pages) {
			*pages = (*pages)[:target]
		}
	}
	return nil
}

func decodeWALPages(data []byte, txs []walTransaction, key, macKey []byte) ([][][]byte, error) {
	all := make([][][]byte, len(txs))
	for i, tx := range txs {
		all[i] = make([][]byte, len(tx.pages))
		for j, pageNo := range tx.pages {
			off := tx.offsets[j]
			plain, err := decryptPage(data[off:off+dbPageSize], pageNo, key, macKey)
			if err != nil {
				return nil, err
			}
			all[i][j] = plain
		}
	}
	return all, nil
}

func collectWALTransactions(wal []byte) ([]walTransaction, bool) {
	const headerSize = 32
	const frameHeaderSize = 24
	if len(wal) < headerSize {
		return nil, false
	}
	magic := binary.BigEndian.Uint32(wal[:4])
	bigEndian := false
	switch magic {
	case 0x377f0682:
		bigEndian = false
	case 0x377f0683:
		bigEndian = true
	default:
		return nil, false
	}
	if int(binary.BigEndian.Uint32(wal[8:12])) != dbPageSize {
		return nil, false
	}
	readU32 := func(b []byte) uint32 {
		if bigEndian {
			return binary.BigEndian.Uint32(b)
		}
		return binary.LittleEndian.Uint32(b)
	}
	checksum := func(data []byte, s0, s1 uint32) (uint32, uint32) {
		for i := 0; i+8 <= len(data); i += 8 {
			s0 += readU32(data[i:i+4]) + s1
			s1 += readU32(data[i+4:i+8]) + s0
		}
		return s0, s1
	}
	storedH0 := binary.BigEndian.Uint32(wal[24:28])
	storedH1 := binary.BigEndian.Uint32(wal[28:32])
	if c0, c1 := checksum(wal[:24], 0, 0); c0 != storedH0 || c1 != storedH1 {
		return nil, false
	}
	headerSalt := wal[16:24]
	chain := [2]uint32{storedH0, storedH1}
	var txs []walTransaction
	var pending walTransaction
	offset := headerSize
	for offset+frameHeaderSize+dbPageSize <= len(wal) {
		pageNo := binary.BigEndian.Uint32(wal[offset : offset+4])
		dbSize := binary.BigEndian.Uint32(wal[offset+4 : offset+8])
		if !hmac.Equal(wal[offset+8:offset+16], headerSalt) || pageNo == 0 {
			break
		}
		c0 := binary.BigEndian.Uint32(wal[offset+16 : offset+20])
		c1 := binary.BigEndian.Uint32(wal[offset+20 : offset+24])
		mid0, mid1 := checksum(wal[offset:offset+8], chain[0], chain[1])
		e0, e1 := checksum(wal[offset+frameHeaderSize:offset+frameHeaderSize+dbPageSize], mid0, mid1)
		if e0 != c0 || e1 != c1 {
			break
		}
		chain = [2]uint32{c0, c1}
		pending.pages = append(pending.pages, pageNo)
		pending.offsets = append(pending.offsets, offset+frameHeaderSize)
		if dbSize != 0 {
			pending.dbSize = dbSize
			txs = append(txs, pending)
			pending = walTransaction{}
		}
		offset += frameHeaderSize + dbPageSize
	}
	return txs, len(txs) > 0
}

func pbkdf2SHA512(password, salt []byte, iter, keyLen int) []byte {
	const hLen = 64
	blocks := (keyLen + hLen - 1) / hLen
	out := make([]byte, 0, blocks*hLen)
	var counter [4]byte
	for i := 1; i <= blocks; i++ {
		binary.BigEndian.PutUint32(counter[:], uint32(i))
		mac := hmac.New(sha512.New, password)
		mac.Write(salt)
		mac.Write(counter[:])
		u := mac.Sum(nil)
		t := append([]byte(nil), u...)
		for j := 1; j < iter; j++ {
			mac = hmac.New(sha512.New, password)
			mac.Write(u)
			u = mac.Sum(nil)
			for k := range t {
				t[k] ^= u[k]
			}
		}
		out = append(out, t...)
	}
	return out[:keyLen]
}

func bestEmoticonURL(fields []sql.NullString) string {
	var urls []string
	seen := make(map[string]bool)
	for _, f := range fields {
		if !f.Valid {
			continue
		}
		for _, u := range extractURLs(f.String) {
			if !seen[u] {
				seen[u] = true
				urls = append(urls, u)
			}
		}
	}
	if len(urls) == 0 {
		return ""
	}
	best := urls[0]
	bestScore := scoreEmoticonURL(best)
	for _, u := range urls[1:] {
		score := scoreEmoticonURL(u)
		if score > bestScore || (score == bestScore && len(u) > len(best)) {
			best, bestScore = u, score
		}
	}
	return best
}

func extractURLs(value string) []string {
	var out []string
	for start := 0; start < len(value); {
		rest := value[start:]
		i := strings.Index(rest, "http://")
		j := strings.Index(rest, "https://")
		next := -1
		if i >= 0 && j >= 0 {
			next = min(i, j)
		} else if i >= 0 {
			next = i
		} else if j >= 0 {
			next = j
		}
		if next < 0 {
			break
		}
		abs := start + next
		end := len(value)
		for k, r := range value[abs:] {
			if r == ' ' || r == '\n' || r == '\t' || r == '"' || r == '\'' || r == '<' || r == '>' || r == '\\' {
				end = abs + k
				break
			}
		}
		u := value[abs:end]
		if strings.HasPrefix(u, "http://") {
			u = "https://" + strings.TrimPrefix(u, "http://")
		}
		out = append(out, u)
		start = end
	}
	return out
}

func scoreEmoticonURL(raw string) int {
	u := strings.ToLower(raw)
	score := 0
	if strings.HasPrefix(u, "https://") {
		score += 20
	}
	if strings.Contains(u, "/stodownload") {
		score += 1000
	}
	if strings.Contains(u, "wxapp.tc.qq.com") {
		score += 500
	} else if strings.Contains(u, "vweixinf.tc.qq.com") {
		score += 400
	}
	if strings.Contains(u, "filekey=") {
		score += 100
	}
	if strings.Contains(u, "mmbiz.qpic.cn") {
		score -= 300
	}
	if strings.Contains(u, "/mmemoticon/") {
		score -= 100
	}
	return score
}
