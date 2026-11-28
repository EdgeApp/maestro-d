package core

import (
	"fmt"
	"path/filepath"
	"strings"
)

// mediaMIMETypes maps a lowercase file extension (without the dot) to its MIME
// type. This is the allowlist of media the `addMedia` command accepts across
// drivers — mirroring the set real devices' Photos / MediaStore pickers index.
// Audio is Android only: iOS drivers refuse it (ValidateIOSMediaFiles).
var mediaMIMETypes = map[string]string{
	"jpg":  "image/jpeg",
	"jpeg": "image/jpeg",
	"png":  "image/png",
	"gif":  "image/gif",
	"webp": "image/webp",
	"heic": "image/heic",
	"heif": "image/heif",
	"bmp":  "image/bmp",
	"mp4":  "video/mp4",
	"mov":  "video/quicktime",
	"m4v":  "video/x-m4v",
	"mp3":  "audio/mpeg",
	"m4a":  "audio/mp4",
	"aac":  "audio/aac",
	"wav":  "audio/wav",
	"ogg":  "audio/ogg",
	"flac": "audio/flac",
}

// mediaExtensionOrder lists the supported extensions for error messages:
// images, then video, then audio. It holds every key of mediaMIMETypes.
var mediaExtensionOrder = []string{
	"jpg", "jpeg", "png", "gif", "webp", "heic", "heif", "bmp",
	"mp4", "mov", "m4v",
	"mp3", "m4a", "aac", "wav", "ogg", "flac",
}

// MediaMIMEType returns the MIME type for a media file path based on its
// extension, and whether the extension is supported.
func MediaMIMEType(path string) (string, bool) {
	ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(path)), ".")
	mime, ok := mediaMIMETypes[ext]
	return mime, ok
}

// IsVideoMedia reports whether the path's extension is a supported video type.
func IsVideoMedia(path string) bool {
	mime, ok := MediaMIMEType(path)
	return ok && strings.HasPrefix(mime, "video/")
}

// IsAudioMedia reports whether the path's extension is a supported audio type.
func IsAudioMedia(path string) bool {
	mime, ok := MediaMIMEType(path)
	return ok && strings.HasPrefix(mime, "audio/")
}

// ValidateMediaFiles checks that every path has a supported media extension,
// returning an error naming the first unsupported file. An empty list is an
// error (nothing to add).
func ValidateMediaFiles(paths []string) error {
	if len(paths) == 0 {
		return fmt.Errorf("no media files specified")
	}
	for _, p := range paths {
		if _, ok := MediaMIMEType(p); !ok {
			return fmt.Errorf("unsupported media type for %q (supported: %s)", p,
				strings.Join(mediaExtensionOrder, ", "))
		}
	}
	return nil
}

// ValidateIOSMediaFiles is ValidateMediaFiles for the iOS drivers, which add
// media to the Photos library: audio is refused, since no tooling can write
// to an iOS device's Music library.
func ValidateIOSMediaFiles(paths []string) error {
	if err := ValidateMediaFiles(paths); err != nil {
		return err
	}
	for _, p := range paths {
		if IsAudioMedia(p) {
			return fmt.Errorf("audio is not supported on iOS (the Music library cannot be written): %q", p)
		}
	}
	return nil
}

// AndroidMediaDir is the directory addMedia pushes a file to on an Android
// device: Pictures for images, Movies for video and Music for audio, each in
// a MaestroRunner folder, so MediaStore indexes it into the matching
// collection.
func AndroidMediaDir(path string) string {
	switch {
	case IsVideoMedia(path):
		return "/sdcard/Movies/MaestroRunner"
	case IsAudioMedia(path):
		return "/sdcard/Music/MaestroRunner"
	default:
		return "/sdcard/Pictures/MaestroRunner"
	}
}

// AndroidMediaDevice is an Android device addMedia can push a file to.
type AndroidMediaDevice interface {
	Shell(cmd string) (string, error)
	Push(local, remote string) error
}

// PushAndroidMedia pushes file into its AndroidMediaDir on dev and has
// MediaStore scan it, so the device's pickers and its MediaStore collection
// for that type list it. The MEDIA_SCANNER_SCAN_FILE broadcast is deprecated
// and unreliable on API 29+, so the file is scanned directly through
// `content`; the broadcast is the fallback on older devices where the method
// is unavailable.
func PushAndroidMedia(dev AndroidMediaDevice, file string) error {
	destDir := AndroidMediaDir(file)
	if _, err := dev.Shell("mkdir -p " + ShellQuote(destDir)); err != nil {
		return fmt.Errorf("cannot create %s: %w", destDir, err)
	}
	remote := destDir + "/" + filepath.Base(file)
	if err := dev.Push(file, remote); err != nil {
		return fmt.Errorf("cannot push to %s: %w", remote, err)
	}
	scan := fmt.Sprintf("content call --uri content://media --method scan_file --arg %s", ShellQuote(remote))
	if _, err := dev.Shell(scan); err != nil {
		_, _ = dev.Shell(fmt.Sprintf("am broadcast -a android.intent.action.MEDIA_SCANNER_SCAN_FILE -d %s",
			ShellQuote("file://"+remote)))
	}
	return nil
}
