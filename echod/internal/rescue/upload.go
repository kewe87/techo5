//go:build linux

package rescue

import (
	"bufio"
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"strings"
)

// A release is uploaded as three files picked in one go: its manifest, the signature, and one file it names.
// They come in whatever order the browser has them, under whatever names a download left them with, so what
// each one is shows in it first and in its name second.

// maxParts is how many files are looked through at the most.
const maxParts = 8

var errTwice = errors.New("rescue: two of the files are of the same kind")

// missing is an upload without all its files: the keys of the page's words for those that are not there.
type missing []string

func (m missing) Error() string { return "rescue: missing from the upload: " + strings.Join(m, ", ") }

// The kinds of file, each the key of the page's words for it.
const (
	partManifest = "upload_manifest"
	partSig      = "upload_sig"
	partFile     = "upload_file"
)

// partOf is what a file is, by how it starts and else by its name. Being wrong here is harmless: every file is
// held to what it was taken for.
func partOf(name string, head []byte) string {
	text := bytes.TrimSpace(bytes.TrimPrefix(head, []byte("\ufeff")))
	raw, err := base64.StdEncoding.DecodeString(string(text))
	switch name = strings.ToLower(name); {
	case bytes.HasPrefix(head, []byte("ANDROID!")), bytes.HasPrefix(head, []byte{0x1f, 0x8b}):
		return partFile
	case bytes.HasPrefix(text, []byte("{")):
		return partManifest
	case err == nil && len(raw) == ed25519.SignatureSize, strings.Contains(name, ".sig"):
		return partSig
	case strings.Contains(name, ".json"):
		return partManifest
	}
	return partFile
}

// receive takes the files of an upload. The large one is written away as it arrives: once the signature was
// found right when the other two came first, and otherwise only held until they are there.
func (g *Guard) receive(parts *multipart.Reader) (fw Firmware, err error) {
	have := map[string][]byte{}
	var early *held
	defer func() {
		if err == nil {
			return
		}
		if early != nil {
			g.Unstage(early.file)
		}
		if fw.file != "" {
			g.Unstage(fw.file)
		}
		fw = Firmware{}
	}()
	for range maxParts {
		p, err := parts.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fw, fmt.Errorf("rescue: receiving the files: %w", err)
		}
		if p.FileName() == "" {
			continue // a field nothing was picked in
		}
		b := bufio.NewReader(p)
		head, _ := b.Peek(512)
		kind := partOf(p.FileName(), head)
		if _, there := have[kind]; there {
			return fw, errTwice
		}
		if kind != partFile {
			most := maxManifest
			if kind == partSig {
				most = maxSignature
			}
			x, err := io.ReadAll(io.LimitReader(b, int64(most)+1))
			if err == nil && len(x) > most {
				err = fmt.Errorf("it is larger than %d bytes", most)
			}
			if err != nil {
				return fw, fmt.Errorf("rescue: receiving %s: %w", p.FileName(), err)
			}
			have[kind] = x
			continue
		}
		have[kind] = nil
		if have[partManifest] != nil && have[partSig] != nil {
			if fw, err = g.Take(have[partManifest], have[partSig], b); err != nil {
				return fw, err
			}
			continue
		}
		h, err := g.hold(b, g.holds())
		if err != nil {
			return fw, err
		}
		early = &h
	}
	var gone missing
	for _, kind := range []string{partManifest, partSig, partFile} {
		if _, there := have[kind]; !there {
			gone = append(gone, kind)
		}
	}
	if gone != nil {
		return fw, gone
	}
	if early != nil {
		return g.takeHeld(have[partManifest], have[partSig], *early)
	}
	return fw, nil
}
