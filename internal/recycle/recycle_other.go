//go:build !windows

package recycle

func toRecycleBin(string) error { return ErrUnsupported }
