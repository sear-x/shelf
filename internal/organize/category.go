// Package organize sorts the top level of a Downloads folder into type folders.
// It always works from a preview (Plan), never overwrites a file, and journals every
// move so the last sort can be undone.
package organize

import (
	"path/filepath"
	"strings"
)

// Categories are the type folders, in display order.
var Categories = []string{"Documents", "Images", "Installers", "Archives", "Video", "Audio", "Code", "Other"}

var extCategory = func() map[string]string {
	groups := map[string]string{
		"Documents":  "pdf doc docx odt rtf txt md xls xlsx xlsm ods csv tsv ppt pptx odp epub mobi pages key numbers tex xps oxps",
		"Images":     "jpg jpeg png gif bmp webp svg ico tif tiff heic heif avif psd raw cr2 nef dng",
		"Installers": "exe msi msix msixbundle appx appxbundle dmg pkg deb rpm apk",
		"Archives":   "zip rar 7z tar gz tgz bz2 xz zst iso cab",
		"Video":      "mp4 mkv mov avi webm wmv flv m4v mpg mpeg",
		"Audio":      "mp3 wav flac aac ogg m4a wma opus mid midi",
		"Code": "js mjs cjs ts tsx jsx py go rs java kt c h cpp hpp cs rb php html htm css scss json " +
			"xml yaml yml toml ini sh ps1 psm1 bat cmd sql ipynb lua swift dart vue",
	}
	m := map[string]string{}
	for cat, exts := range groups {
		for _, e := range strings.Fields(exts) {
			m["."+e] = cat
		}
	}
	return m
}()

// CategoryOf returns the type folder for a file name.
func CategoryOf(name string) string {
	if c, ok := extCategory[strings.ToLower(filepath.Ext(name))]; ok {
		return c
	}
	return "Other"
}

// partialExts are unfinished downloads that must never be moved.
var partialExts = map[string]bool{
	".crdownload": true, ".part": true, ".partial": true, ".tmp": true, ".download": true, ".opdownload": true,
}

// skipNames are Windows housekeeping files.
var skipNames = map[string]bool{"desktop.ini": true, "thumbs.db": true}

func isCategory(name string) bool {
	for _, c := range Categories {
		if strings.EqualFold(c, name) {
			return true
		}
	}
	return false
}
