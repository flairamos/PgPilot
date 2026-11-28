//go:build !windows

package securestore

// 非 Windows 平台的文件实现：仅用于开发与测试环境。
// AES-GCM 加密落盘；主密钥保存于数据目录内（权限 0600）。
// 生产目标平台（Windows）使用 Credential Manager，不受本文件影响。

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

const dirPerm = 0o700
const filePerm = 0o600

func storeDir() (string, error) {
	base := os.Getenv("PGPILOT_DATA_DIR")
	if base == "" {
		var err error
		base, err = os.UserConfigDir() // Linux: ~/.config
		if err != nil {
			return "", fmt.Errorf("%w: %v", ErrUnavailable, err)
		}
	}
	dir := filepath.Join(base, "PgPilot", "credentials")
	if err := os.MkdirAll(dir, dirPerm); err != nil {
		return "", fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	return dir, nil
}

// getAEAD 读取（或首次生成）本地主密钥并构造 AEAD。
func getAEAD() (cipher.AEAD, error) {
	dir, err := storeDir()
	if err != nil {
		return nil, err
	}
	keyPath := filepath.Join(dir, ".key")
	key, err := os.ReadFile(keyPath)
	if errors.Is(err, os.ErrNotExist) {
		key = make([]byte, 32)
		if _, err := rand.Read(key); err != nil {
			return nil, err
		}
		if err := os.WriteFile(keyPath, key, filePerm); err != nil {
			return nil, err
		}
	} else if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	if len(key) != 32 {
		return nil, fmt.Errorf("%w: bad key file", ErrUnavailable)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// 文件名编码：target 含 '/'，做安全转义。
func targetFile(target string) (string, error) {
	dir, err := storeDir()
	if err != nil {
		return "", err
	}
	var b strings.Builder
	for _, r := range target {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			b.WriteRune(r)
		default:
			fmt.Fprintf(&b, "%%%04x", r)
		}
	}
	return filepath.Join(dir, b.String()+".bin"), nil
}

var mu sync.Mutex

func platformSave(target, secret string) error {
	mu.Lock()
	defer mu.Unlock()
	aead, err := getAEAD()
	if err != nil {
		return err
	}
	path, err := targetFile(target)
	if err != nil {
		return err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return err
	}
	data := nonce
	data = append(data, aead.Seal(nil, nonce, []byte(secret), []byte(target))...)
	return os.WriteFile(path, data, filePerm)
}

func platformLoad(target string) (string, error) {
	mu.Lock()
	defer mu.Unlock()
	aead, err := getAEAD()
	if err != nil {
		return "", err
	}
	path, err := targetFile(target)
	if err != nil {
		return "", err
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", ErrNotFound
	} else if err != nil {
		return "", fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	ns := aead.NonceSize()
	if len(data) < ns {
		return "", fmt.Errorf("%w: corrupt data", ErrUnavailable)
	}
	plain, err := aead.Open(nil, data[:ns], data[ns:], []byte(target))
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	return string(plain), nil
}

func platformDelete(target string) error {
	mu.Lock()
	defer mu.Unlock()
	path, err := targetFile(target)
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
