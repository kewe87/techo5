package setup

import (
	"fmt"
	"html"
	"regexp"
	"slices"
	"strings"

	"github.com/HuskerMinion/techo5/echod/internal/feature/addons"
	"github.com/HuskerMinion/techo5/echod/internal/feature/addons/catalog"
	"github.com/HuskerMinion/techo5/echod/pkg/addonapi"
)

// What an install asks of the owner, for the Add-ons card and for the device's own screen (the add-on sources'
// page, feature/display): one list of lines, so that the two never say different things.

// Ask is a line of what an add-on asks for; Bold is one not to be passed over.
type Ask struct {
	Text string
	Bold bool
}

// Consent is everything an install shows before it goes ahead: what the add-on asks for, the warning, and the
// words of the box that has to be ticked.
type Consent struct {
	Asks    []Ask
	Warning string
	Box     string
}

// ConsentFor is l's, in plain words for a screen.
func ConsentFor(l addons.Listing) Consent {
	plain := func(s string) string { return s }
	return Consent{
		Asks:    askLines(l.Version, l.Files, l.AsRoot, plain, plain),
		Warning: untagged(tr("web_addons_warning")),
		Box:     fmt.Sprintf(untagged(tr("web_addons_box_s_s")), l.Addon.Name, l.Addon.Author),
	}
}

var tags = regexp.MustCompile(`<[^>]*>`)

// untagged is a page's text without its markup.
func untagged(s string) string { return html.UnescapeString(tags.ReplaceAllString(s, "")) }

// askLines is what a version asks of the device, with the extra files this device's build brings, so the owner
// sees everything that is downloaded. text marks up what the catalog says, and file a file's name.
func askLines(v catalog.Version, files []catalog.File, asRoot bool, text, file func(string) string) []Ask {
	var out []Ask
	if len(v.Ports) == 0 {
		out = append(out, Ask{Text: tr("web_addons_ports_none")})
	} else {
		var ps []string
		for _, p := range v.Ports {
			ps = append(ps, text(p.String()+" ("+p.Why+")"))
		}
		out = append(out, Ask{Text: trf("web_addons_ports_s", strings.Join(ps, ", "))})
	}
	switch {
	case asRoot && v.Root:
		out = append(out, Ask{tr("web_addons_runs_as_root"), true})
	case asRoot:
		out = append(out, Ask{tr("web_addons_runs_as_root_here"), true})
	default:
		out = append(out, Ask{Text: tr("web_addons_runs_as_user")})
	}
	if len(files) > 0 {
		var fs []string
		for _, f := range files {
			fs = append(fs, file(f.Name)+" ("+fileSize(f.Size)+")")
		}
		out = append(out, Ask{Text: trf("web_addons_downloads_s", strings.Join(fs, ", "))})
	}
	// A line for each capability of the add-on API the version uses, in the order pkg/addonapi lists them.
	for _, c := range addonapi.Capabilities {
		if !slices.Contains(v.Capabilities, c) {
			continue
		}
		out = append(out, Ask{text(capabilityLine(c, v)), slices.Contains(boldCapabilities, c)})
		// What the assistant's commands send out and to whom, as the author wrote it and the catalog's
		// review checked it.
		if c == addonapi.CapAssistant && v.Assistant != nil {
			out = append(out, Ask{trf("web_addon_assistant_sends_s", text(addonapi.StripHidden(v.Assistant.Sends))), true})
		}
	}
	return append(out, Ask{Text: trf("web_addons_uses_d_d", v.MemoryMB+v.TmpMB, v.DiskMB)})
}

// AddonBusy is what the add-ons are busy with, in plain words; "" when nothing is.
func AddonBusy() string {
	j, on := addons.Get().Busy()
	if !on {
		return ""
	}
	key := addonsBusyWords[j.What]
	if key == "" {
		key = "web_addons_busy_working_on_s"
	}
	said := trf(key, j.ID+" "+j.Version)
	if j.What == "downloading" {
		said += fmt.Sprintf(": %d%%", int(j.At*100))
	}
	return said
}
