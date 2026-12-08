//go:build !windows

package config

func knownDownloads() (string, bool) { return "", false }
