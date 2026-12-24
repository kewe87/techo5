package config

import (
	"errors"
	"net/url"
	"strings"
)

// Update is which releases the device follows. The channel is a name rather than a URL: where each
// one points is compiled in, so this cannot be used to send the device somewhere else for its next
// binary.
type Update struct {
	Channel string `json:"channel"`

	// LastVersion is the build Home Assistant was last told about. It moves only once the telling has
	// happened, so a version that changed while nothing was listening is still reported later.
	LastVersion string `json:"last_version"`

	// AutoInstall installs an update the channel offers by itself, while the device is not in use,
	// for a device nobody is going to press Install on: one with no Home Assistant, far away.
	AutoInstall bool `json:"auto_install,omitempty"`

	// AutoTime is when AutoInstall installs.
	AutoTime InstallTime `json:"auto_time,omitempty"`

	// HeldBack is the release a rollback went back from: Home Assistant's Roll back button, or the
	// device's own when the release did not stay up. Installing updates by themselves leaves it, and
	// anything no newer, alone, so the same release is not put back; one newer than it is installed as
	// usual. Pressing Install still installs it.
	HeldBack string `json:"held_back,omitempty"`

	// Tried is the release the last install switched to, and TriedBoot the boot it did so in. A later
	// boot that runs an older one is that release not having stayed up: a rootfs slot goes back without
	// leaving any other word of it.
	Tried     string `json:"tried,omitempty"`
	TriedBoot string `json:"tried_boot,omitempty"`

	// Source is a folder on the owner's own network that holds a release's files as downloaded, for a
	// device kept off the internet. Empty means GitHub, as always. With one set the device reads nothing
	// from GitHub: the same signed manifest is checked, and only its file names are asked of the folder.
	// It is the device's own, wiped by a reset and never carried by a settings file (KeepOwn).
	Source string `json:"source,omitempty"`
}

// NormalizeSource checks an update source typed on the setup page and returns it as it is kept: http or
// https, a host, no login in it, no query or fragment, and a path that ends in a slash so a file name
// can follow. Empty is allowed and means GitHub.
func NormalizeSource(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", nil
	}
	u, err := url.Parse(s)
	switch {
	case err != nil:
		return "", errors.New("that is not an address")
	case u.Scheme != "http" && u.Scheme != "https":
		return "", errors.New("the address has to start with http:// or https://")
	case u.Hostname() == "":
		return "", errors.New("the address needs a host")
	case u.User != nil:
		return "", errors.New("the address cannot carry a login")
	case u.RawQuery != "" || u.Fragment != "" || strings.Contains(s, "?") || strings.Contains(s, "#"):
		return "", errors.New("the address cannot have a query or a fragment")
	}
	if !strings.HasSuffix(u.Path, "/") {
		u.Path += "/"
		if u.RawPath != "" {
			u.RawPath += "/"
		}
	}
	return u.String(), nil
}

// InstallTime is when updates that install by themselves do so. Any value but InstallWhenIdle is
// overnight, which is what settings saved before there was a choice say.
type InstallTime string

const (
	// InstallOvernight is between 2 and 5 in the morning.
	InstallOvernight InstallTime = ""

	// InstallWhenIdle is at any time of day, once the device has not been used for a while.
	InstallWhenIdle InstallTime = "when_idle"
)

// Label is how the setting is shown.
func (t InstallTime) Label() string {
	if t == InstallWhenIdle {
		return "When idle"
	}
	return "Overnight"
}

// InstallTimes is every choice, in the order offered.
func InstallTimes() []InstallTime { return []InstallTime{InstallOvernight, InstallWhenIdle} }

const DefaultChannel = "stable"

func defaultUpdate() Update {
	return Update{Channel: DefaultChannel}
}

type UpdateWriter struct{ st *Store }

func (w UpdateWriter) Channel(v string) error {
	return w.st.Update(func(c *Config) { c.Update.Channel = v })
}

// Source keeps an update source, which it checks first (NormalizeSource).
func (w UpdateWriter) Source(v string) error {
	v, err := NormalizeSource(v)
	if err != nil {
		return err
	}
	return w.st.Update(func(c *Config) { c.Update.Source = v })
}

func (w UpdateWriter) AutoInstall(v bool) error {
	return w.st.Update(func(c *Config) { c.Update.AutoInstall = v })
}

func (w UpdateWriter) AutoTime(v InstallTime) error {
	return w.st.Update(func(c *Config) { c.Update.AutoTime = v })
}

func (w UpdateWriter) LastVersion(v string) error {
	return w.st.Update(func(c *Config) { c.Update.LastVersion = v })
}

func (w UpdateWriter) HeldBack(v string) error {
	return w.st.Update(func(c *Config) { c.Update.HeldBack = v })
}

// Tried records the release an install switched to and the boot it did so in; "" for none.
func (w UpdateWriter) Tried(version, boot string) error {
	return w.st.Update(func(c *Config) { c.Update.Tried, c.Update.TriedBoot = version, boot })
}
