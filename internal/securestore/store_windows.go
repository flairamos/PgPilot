//go:build windows

package securestore

import (
	"errors"
	"fmt"
	"syscall"

	"github.com/danieljoos/wincred"
)

// windows ERROR_NOT_FOUND (1168)：凭据条目不存在。
const errNotFound = syscall.Errno(1168)

func platformSave(target, secret string) error {
	c := wincred.NewGenericCredential(target)
	c.CredentialBlob = []byte(secret)
	return c.Write()
}

func platformLoad(target string) (string, error) {
	c, err := wincred.GetGenericCredential(target)
	if err != nil {
		if errors.Is(err, errNotFound) {
			return "", ErrNotFound
		}
		return "", fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	return string(c.CredentialBlob), nil
}

func platformDelete(target string) error {
	c := wincred.NewGenericCredential(target)
	err := c.Delete()
	if err != nil && errors.Is(err, errNotFound) {
		return nil // 幂等
	}
	return err
}
