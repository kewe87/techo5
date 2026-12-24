package update

import (
	"context"
	"fmt"
	"net"
	"net/http"
)

// What the rescue system (cmd/techo5-rescue) needs of the updater: a release's manifest that did not come
// from a channel but from the person at the device, held to the same key and the same rules.

// ReleaseKey is the public key a release's manifest is believed with.
func ReleaseKey() string { return releaseKey }

// RootfsKey is the key this build's root filesystem is published under in a manifest's Rootfs.
func RootfsKey() string { return rootfsArch() }

// ReadSigned is the manifest in body, once sig is key's signature over exactly those bytes and it describes
// something installable (Valid). A manifest past its expiry is still read: going back to an older release is
// a repair the owner may choose, and Expired says so.
func ReadSigned(key string, body, sig []byte) (Manifest, error) {
	if len(body) > maxManifest {
		return Manifest{}, fmt.Errorf("update: the manifest is larger than %d bytes", maxManifest)
	}
	if err := verify(body, sig, key); err != nil {
		return Manifest{}, err
	}
	var m Manifest
	if err := decodeManifest(body, "manifest.json", &m); err != nil {
		return Manifest{}, err
	}
	if err := m.Valid(); err != nil {
		return Manifest{}, err
	}
	return m, nil
}

// FetchRelease is the stable channel's manifest from the address built in, held to key. Unlike Fetch it asks
// neither a custom server, whose key is not the release's, nor an update source the owner set: the rescue
// system may be there because of what came from one.
func FetchRelease(ctx context.Context, key string) (Manifest, error) {
	if !clockSet() {
		return Manifest{}, ErrClock
	}
	ctx, cancel := context.WithTimeout(ctx, manifestTimeout)
	defer cancel()
	url := channelURL(Stable)
	body, err := get(ctx, url, maxManifest)
	if err != nil {
		return Manifest{}, err
	}
	sig, err := get(ctx, url+".sig", 1<<10)
	if err != nil {
		return Manifest{}, fmt.Errorf("update: the manifest has no signature: %w", err)
	}
	m, err := ReadSigned(key, body, sig)
	if err != nil {
		return Manifest{}, err
	}
	return m, m.notExpired()
}

// LinkTransport is the updater's transport for an address the owner gave: certificates checked against the
// image's own roots alone, no proxy, and every connection made by dial, which can refuse one.
func LinkTransport(dial func(ctx context.Context, network, addr string) (net.Conn, error)) http.RoundTripper {
	return &publicTransport{dial: dial}
}

// Through is ctx for a Download made with c, for a file from an address the owner gave: its tries, resumes and
// checks stay the same, and errors and the log have its address without a login and a query.
func Through(ctx context.Context, c *http.Client) context.Context { return withClient(ctx, c) }

// Older is whether offered ranks below running. Versions that cannot be ranked are not older.
func Older(offered, running string) bool { return notOlder(offered, running) != nil }
