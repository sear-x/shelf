//go:build !windows

package organize

import (
	"fmt"
	"os"
)

// moveNoReplace links dst to src (which fails if dst exists) and then removes src.
func moveNoReplace(src, dst string) error {
	if err := os.Link(src, dst); err != nil {
		return fmt.Errorf("move %s: %w", src, err)
	}
	return os.Remove(src)
}
