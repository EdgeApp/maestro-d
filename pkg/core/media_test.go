package core

import (
	"errors"
	"strings"
	"testing"
)

func TestMediaMIMEType(t *testing.T) {
	cases := []struct {
		path string
		mime string
		ok   bool
	}{
		{"a.jpg", "image/jpeg", true},
		{"a.JPEG", "image/jpeg", true},
		{"dir/b.png", "image/png", true},
		{"c.mp4", "video/mp4", true},
		{"d.mov", "video/quicktime", true},
		{"e.txt", "", false},
		{"noext", "", false},
	}
	for _, c := range cases {
		mime, ok := MediaMIMEType(c.path)
		if ok != c.ok || mime != c.mime {
			t.Errorf("MediaMIMEType(%q) = (%q,%v), want (%q,%v)", c.path, mime, ok, c.mime, c.ok)
		}
	}
}

func TestIsVideoMedia(t *testing.T) {
	if !IsVideoMedia("x.mp4") {
		t.Error("mp4 should be video")
	}
	if IsVideoMedia("x.png") {
		t.Error("png should not be video")
	}
}

func TestValidateMediaFiles(t *testing.T) {
	if err := ValidateMediaFiles(nil); err == nil {
		t.Error("empty list should error")
	}
	if err := ValidateMediaFiles([]string{"a.jpg", "b.mp4"}); err != nil {
		t.Errorf("valid files errored: %v", err)
	}
	if err := ValidateMediaFiles([]string{"a.jpg", "b.exe"}); err == nil {
		t.Error("unsupported file should error")
	}
}

func TestMediaMIMETypeAudio(t *testing.T) {
	cases := map[string]string{
		"song.mp3":  "audio/mpeg",
		"song.MP3":  "audio/mpeg",
		"song.m4a":  "audio/mp4",
		"song.aac":  "audio/aac",
		"song.wav":  "audio/wav",
		"song.ogg":  "audio/ogg",
		"song.flac": "audio/flac",
	}
	for path, want := range cases {
		mime, ok := MediaMIMEType(path)
		if !ok || mime != want {
			t.Errorf("MediaMIMEType(%q) = (%q,%v), want (%q,true)", path, mime, ok, want)
		}
		if !IsAudioMedia(path) || IsVideoMedia(path) {
			t.Errorf("%q: IsAudioMedia=%v IsVideoMedia=%v, want audio only", path, IsAudioMedia(path), IsVideoMedia(path))
		}
	}
	if IsAudioMedia("x.mp4") || IsAudioMedia("x.png") || IsAudioMedia("x.txt") {
		t.Error("video, image and unsupported files must not be audio")
	}
}

func TestMediaExtensionOrderMatchesTable(t *testing.T) {
	if len(mediaExtensionOrder) != len(mediaMIMETypes) {
		t.Fatalf("mediaExtensionOrder has %d entries, mediaMIMETypes %d", len(mediaExtensionOrder), len(mediaMIMETypes))
	}
	for _, ext := range mediaExtensionOrder {
		if _, ok := mediaMIMETypes[ext]; !ok {
			t.Errorf("mediaExtensionOrder lists %q, which mediaMIMETypes lacks", ext)
		}
	}
}

func TestValidateMediaFilesAudio(t *testing.T) {
	if err := ValidateMediaFiles([]string{"walkup.mp3", "a.m4a", "b.aac", "c.wav", "d.ogg", "e.flac"}); err != nil {
		t.Errorf("audio files errored: %v", err)
	}
	err := ValidateMediaFiles([]string{"notes.txt"})
	if err == nil || !strings.Contains(err.Error(), "m4v, mp3, m4a, aac, wav, ogg, flac") {
		t.Errorf("unsupported-type error = %v, want it to list the audio types", err)
	}
}

func TestValidateIOSMediaFiles(t *testing.T) {
	if err := ValidateIOSMediaFiles([]string{"a.jpg", "b.mov"}); err != nil {
		t.Errorf("images and video errored: %v", err)
	}
	err := ValidateIOSMediaFiles([]string{"a.jpg", "walkup.mp3"})
	if err == nil || !strings.Contains(err.Error(), "audio is not supported on iOS (the Music library cannot be written)") ||
		!strings.Contains(err.Error(), "walkup.mp3") {
		t.Errorf("err = %v, want the iOS audio refusal naming the file", err)
	}
	// An unsupported type still gets the generic error, not the audio one.
	if err := ValidateIOSMediaFiles([]string{"notes.txt"}); err == nil || !strings.Contains(err.Error(), "unsupported media type") {
		t.Errorf("err = %v, want the unsupported-type error", err)
	}
	if err := ValidateIOSMediaFiles(nil); err == nil {
		t.Error("empty list should error")
	}
}

func TestAndroidMediaDir(t *testing.T) {
	cases := map[string]string{
		"a.jpg":      "/sdcard/Pictures/MaestroRunner",
		"b.mp4":      "/sdcard/Movies/MaestroRunner",
		"walkup.mp3": "/sdcard/Music/MaestroRunner",
		"c.flac":     "/sdcard/Music/MaestroRunner",
	}
	for path, want := range cases {
		if got := AndroidMediaDir(path); got != want {
			t.Errorf("AndroidMediaDir(%q) = %q, want %q", path, got, want)
		}
	}
}

// fakeMediaDevice records shell commands and pushes; failOn makes any shell
// command containing it fail.
type fakeMediaDevice struct {
	commands []string
	pushes   [][2]string
	failOn   string
	pushErr  error
}

func (f *fakeMediaDevice) Shell(cmd string) (string, error) {
	f.commands = append(f.commands, cmd)
	if f.failOn != "" && strings.Contains(cmd, f.failOn) {
		return "", errors.New("shell failed")
	}
	return "", nil
}

func (f *fakeMediaDevice) Push(local, remote string) error {
	f.pushes = append(f.pushes, [2]string{local, remote})
	return f.pushErr
}

func TestPushAndroidMediaAudio(t *testing.T) {
	dev := &fakeMediaDevice{}
	if err := PushAndroidMedia(dev, "dir/walkup.mp3"); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"mkdir -p '/sdcard/Music/MaestroRunner'",
		"content call --uri content://media --method scan_file --arg '/sdcard/Music/MaestroRunner/walkup.mp3'",
	}
	if strings.Join(dev.commands, "\n") != strings.Join(want, "\n") {
		t.Errorf("commands = %q, want %q", dev.commands, want)
	}
	if len(dev.pushes) != 1 || dev.pushes[0] != [2]string{"dir/walkup.mp3", "/sdcard/Music/MaestroRunner/walkup.mp3"} {
		t.Errorf("pushes = %v", dev.pushes)
	}
}

func TestPushAndroidMediaScanFallback(t *testing.T) {
	dev := &fakeMediaDevice{failOn: "scan_file"}
	if err := PushAndroidMedia(dev, "walkup.mp3"); err != nil {
		t.Fatal(err)
	}
	last := dev.commands[len(dev.commands)-1]
	if !strings.Contains(last, "MEDIA_SCANNER_SCAN_FILE") || !strings.Contains(last, "file:///sdcard/Music/MaestroRunner/walkup.mp3") {
		t.Errorf("last command = %q, want the scanner broadcast", last)
	}
}

func TestPushAndroidMediaErrors(t *testing.T) {
	if err := PushAndroidMedia(&fakeMediaDevice{failOn: "mkdir"}, "walkup.mp3"); err == nil {
		t.Error("mkdir failure should error")
	}
	dev := &fakeMediaDevice{pushErr: errors.New("no space")}
	if err := PushAndroidMedia(dev, "walkup.mp3"); err == nil || !strings.Contains(err.Error(), "no space") {
		t.Errorf("err = %v, want the push failure", err)
	}
	for _, c := range dev.commands {
		if strings.Contains(c, "scan_file") {
			t.Error("a failed push must not be scanned")
		}
	}
}
