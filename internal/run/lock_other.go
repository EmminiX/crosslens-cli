//go:build !unix

package run

import (
	"errors"
	"os"
)

// Without flock the lock is a sibling file created exclusively. A holder that dies leaves it
// behind and the operator removes it; this platform is untested (spec section 12).
func tryLock(f *os.File) (bool, error) {
	h, err := os.OpenFile(f.Name()+".held", os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if errors.Is(err, os.ErrExist) {
		return false, nil
	}
	if err == nil {
		h.Close()
	}
	return err == nil, err
}

func unlock(f *os.File) { os.Remove(f.Name() + ".held") }
