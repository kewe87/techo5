//go:build linux

package rescue

import (
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	// defaultName is what this system is called, in every language, unless its image has another name for it.
	defaultName = "Rescue Mode"

	maxName = 16 // letters of a name
	maxSSID = 32 // bytes, by the standard
)

var (
	errNameLines = errors.New("rescue: it has to be one line")
	errNameLong  = errors.New("rescue: it is longer than 16 characters")
	errNameChars = errors.New("rescue: only letters, digits, hyphens and spaces can be in it, and one letter or digit has to be")
)

// ReadName is what this system is called: what whoever built the image put into its file, or defaultName. A
// name that cannot be used is left out and logged, without its text: somebody may have put the wrong file
// there.
func ReadName(p Paths) string {
	f, err := os.Open(p.Name)
	if errors.Is(err, fs.ErrNotExist) {
		return defaultName
	}
	var b []byte
	if err == nil {
		b, err = io.ReadAll(io.LimitReader(f, 256))
		f.Close()
	}
	name := ""
	if err == nil {
		name, err = nameIn(string(b))
	}
	if err != nil {
		slog.Warn("rescue: the name for this system is not used", "file", p.Name, "err", err)
		return defaultName
	}
	return name
}

// nameIn is the name in a file's text.
func nameIn(text string) (string, error) {
	name := strings.Trim(text, " \r\n")
	if strings.ContainsAny(name, "\r\n") {
		return "", errNameLines
	}
	if utf8.RuneCountInString(name) > maxName {
		return "", errNameLong
	}
	some := false
	for _, r := range name {
		word := unicode.IsLetter(r) || unicode.IsDigit(r)
		if !word && r != '-' && r != ' ' {
			return "", errNameChars
		}
		some = some || word
	}
	if !some {
		return "", errNameChars
	}
	return name, nil
}

// apName is the device's own network: this system's name and the last four digits of the Wi-Fi address. Of a
// name in letters that take more than a byte the end may not fit.
func apName(name, mac string) string {
	end := ""
	if digits := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(mac), ":", "")); len(digits) >= 4 {
		end = "-" + digits[len(digits)-4:]
	}
	name = strings.ReplaceAll(name, " ", "-")
	for len(name)+len(end) > maxSSID {
		_, n := utf8.DecodeLastRuneInString(name)
		name = name[:len(name)-n]
	}
	return name + end
}
