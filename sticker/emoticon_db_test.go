package sticker

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha512"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func createFixtureDB(t *testing.T) string {
	t.Helper()
	dbPath := filepath.Join(t.TempDir(), "emoticon.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		`CREATE TABLE kNonStoreEmoticonTable (md5 TEXT, thumb_url TEXT, tp_url TEXT, cdn_url TEXT, extern_url TEXT, encrypt_url TEXT)`,
		`CREATE TABLE kFavEmoticonOrderTable (md5 TEXT)`,
		`INSERT INTO kNonStoreEmoticonTable VALUES ('abc123', '', '', 'https://wxapp.tc.qq.com/stodownload.gif?m=abc123', '', '')`,
		`INSERT INTO kFavEmoticonOrderTable VALUES ('abc123')`,
	} {
		if _, err := db.Exec(stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	return dbPath
}

func TestExtractStickerMetadataFromPlainDB(t *testing.T) {
	dbPath := createFixtureDB(t)
	root := t.TempDir()
	accountDir := filepath.Join(root, "wxid_test", "db_storage", "emoticon")
	if err := os.MkdirAll(accountDir, 0o755); err != nil {
		t.Fatal(err)
	}
	plain, err := os.ReadFile(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(accountDir, "emoticon.db"), plain, 0o600); err != nil {
		t.Fatal(err)
	}

	stickers, err := ExtractStickerMetadataFromDB(root, "wxid_test", strings.Repeat("0", 64))
	if err != nil {
		t.Fatalf("ExtractStickerMetadataFromDB: %v", err)
	}
	if len(stickers) != 1 {
		t.Fatalf("got %d stickers, want 1", len(stickers))
	}
	if stickers[0].ID != "abc123" {
		t.Errorf("ID = %q, want abc123", stickers[0].ID)
	}
	if want := "https://wxapp.tc.qq.com/stodownload.gif?m=abc123"; stickers[0].URL != want {
		t.Errorf("URL = %q, want %q", stickers[0].URL, want)
	}
}

func TestDecryptEmoticonDBPages(t *testing.T) {
	dbPath := createFixtureDB(t)
	plain, err := os.ReadFile(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(plain)%dbPageSize != 0 {
		t.Fatalf("plain db size %d not page aligned", len(plain))
	}

	pass := make([]byte, 32)
	if _, err := rand.Read(pass); err != nil {
		t.Fatal(err)
	}
	salt := make([]byte, dbSaltSize)
	if _, err := rand.Read(salt); err != nil {
		t.Fatal(err)
	}
	macSalt := make([]byte, dbSaltSize)
	for i, b := range salt {
		macSalt[i] = b ^ 0x3a
	}
	key := pbkdf2SHA512(pass, salt, dbPBKDF2Iter, 32)
	macKey := pbkdf2SHA512(key, macSalt, 2, 32)
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatal(err)
	}

	encrypted := make([]byte, len(plain))
	totalPages := len(plain) / dbPageSize
	for i := 0; i < totalPages; i++ {
		pageNo := uint32(i + 1)
		offset := 0
		if pageNo == 1 {
			offset = dbSaltSize
			copy(encrypted[i*dbPageSize:], salt)
		}
		body := plain[i*dbPageSize+offset : i*dbPageSize+(dbPageSize-dbReserve)]
		iv := make([]byte, dbIVSize)
		if _, err := rand.Read(iv); err != nil {
			t.Fatal(err)
		}
		start := i*dbPageSize + offset
		cipher.NewCBCEncrypter(block, iv).CryptBlocks(encrypted[start:start+len(body)], body)

		ivStart := (i+1)*dbPageSize - dbReserve
		copy(encrypted[ivStart:ivStart+dbIVSize], iv)
		mac := hmac.New(sha512.New, macKey)
		pageStart := i * dbPageSize
		mac.Write(encrypted[pageStart+offset : ivStart+dbIVSize])
		var no [4]byte
		binary.LittleEndian.PutUint32(no[:], pageNo)
		mac.Write(no[:])
		copy(encrypted[ivStart+dbIVSize:ivStart+dbIVSize+dbHMACSize], mac.Sum(nil))
	}

	encPath := filepath.Join(t.TempDir(), "encrypted.db")
	if err := os.WriteFile(encPath, encrypted, 0o600); err != nil {
		t.Fatal(err)
	}
	decoded, err := decryptEmoticonDB(encPath, hex.EncodeToString(pass))
	if err != nil {
		t.Fatalf("decrypt: %v", err)
	}
	for page := 0; page < totalPages; page++ {
		start := page * dbPageSize
		for i := start; i < start+(dbPageSize-dbReserve); i++ {
			if decoded[i] != plain[i] {
				t.Fatalf("page %d mismatch at byte %d: got %02x want %02x", page+1, i-start, decoded[i], plain[i])
			}
		}
	}
}
