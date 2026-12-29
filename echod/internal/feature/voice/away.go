package voice

// A wake word said while Home Assistant is away. There is nothing to answer it with: the device says so,
// and listens for a moment for the words it can act on by itself (Away). Once Home Assistant has been
// gone a while, the failure sound gives way to the sentence, or the tone, for that (speaker.NoHomeSound);
// until then, as through a restart or a change of Wi-Fi, it stays the failure sound. The screen says
// why in either case (State.Failed). Wake.NoAwayHelp turns all of it off.

import (
	"embed"
	"strings"
	"time"

	"github.com/HuskerMinion/techo5/echod/internal/config"
	"github.com/HuskerMinion/techo5/echod/internal/feature/feedback"
	"github.com/HuskerMinion/techo5/echod/internal/feature/wakeword"
	"github.com/HuskerMinion/techo5/echod/internal/hardware/speaker"
	"github.com/HuskerMinion/techo5/echod/internal/lib/g711"
	"github.com/HuskerMinion/techo5/echod/internal/lib/hook"
)

const (
	// awayAfter is how long Home Assistant has to have been gone, or not there yet since the device
	// started, before a wake word is told so.
	awayAfter = 2 * time.Minute

	// awayListen is how long after such a wake word, and whatever it was answered with, the device's own
	// words are listened for.
	awayListen = 10 * time.Second
)

// Away fires for a wake word that Home Assistant's pipeline was not there to take, with how long from
// now the words the device acts on by itself are to be listened for (feature/detect). Listeners must not
// block.
var Away hook.Hook[time.Duration]

// homeLinked is whether anything is connected to the API, which the package that knows cannot be imported
// from here for (LinkedBy). Connected but with no voice pipeline is a Home Assistant with no assistant
// for the device, not one that is away.
var homeLinked = func() bool { return false }

// LinkedBy sets how to tell whether Home Assistant is connected at all; only as the program starts.
func LinkedBy(f func() bool) { homeLinked = f }

// sayAway gives what a wake word gets once Home Assistant counts as away; a test stands in.
var sayAway = feedback.FailureSaid

// homeListens notes Home Assistant starting or stopping to take turns: when it last stopped is what
// awayAfter is counted from.
func (c *conversation) homeListens(on bool) {
	if on {
		c.homeLost.Store(0)
		return
	}
	c.homeLost.CompareAndSwap(0, c.now().UnixNano())
}

// homeAway is whether Home Assistant has been gone long enough to say so.
func (c *conversation) homeAway() bool {
	since := c.homeLost.Load()
	return since != 0 && c.now().Sub(time.Unix(0, since)) >= awayAfter && !homeLinked()
}

// awayWake is a turn that could not open because Home Assistant's pipeline is not there. For a wake word,
// and nothing else that asks for a turn, it opens the moment for the device's own words, and reports
// whether it has said that Home Assistant is away in place of the failure sound.
func (c *conversation) awayWake(n nextTurn) (said bool) {
	if !n.woke || n.followUp || config.Get().Wake.NoAwayHelp {
		return false
	}
	var notes []speaker.Note
	if said = c.homeAway(); said {
		notes = speaker.NoHomeSound()
		// Sounds are mixed, not queued: the sentence waits for the wake sound to be over.
		if wait := c.wakeSoundLeft(n); wait > 0 {
			notes = append([]speaker.Note{{Ms: int(wait / time.Millisecond)}}, notes...)
		}
		c.quietAt = c.now()
		sayAway(notes)
	}
	Away.Emit(speaker.Length(notes) + awayListen)
	return said
}

// wakeSoundLeft is how much of the wake sound of this wake word is still to be heard.
func (c *conversation) wakeSoundLeft(n nextTurn) time.Duration {
	if !wakeword.Tones(n.slot, false) {
		return 0
	}
	left := wakeword.ChimeLength(n.slot, false)
	if !n.chimed.IsZero() {
		left -= c.now().Sub(n.chimed)
	}
	return max(left, 0)
}

// The sentence in each language the daemon carries it in (tools/make-offline-prompts.py, which has what
// each says): 8-bit mu-law at 16 kHz, raised here to the speaker's rate.
//
//go:embed say/*.ulaw
var sayFiles embed.FS

const sayRate = 16000

func init() { speaker.NoHomeSpeech = noHomeSpeech }

// noHomeSpeech is the sentence in the screen's language, English where none is chosen; none for a language
// there is no clip in.
func noHomeSpeech() []speaker.Note {
	lang, _, _ := strings.Cut(config.Get().Screen.Language, "-")
	if lang == "" {
		lang = "en"
	}
	b, err := sayFiles.ReadFile("say/" + lang + ".ulaw")
	if err != nil || len(b) == 0 {
		return nil
	}
	// Up to the speaker's rate by straight lines between samples, as the other spoken prompts are: speech
	// at 16 kHz has nothing above 8 kHz to spoil.
	k := speaker.Rate / sayRate
	out := make([]int16, 0, k*len(b))
	for i, code := range b {
		s := int(g711.ULawDecode(code))
		next := s
		if i+1 < len(b) {
			next = int(g711.ULawDecode(b[i+1]))
		}
		for j := 0; j < k; j++ {
			out = append(out, int16(s+(next-s)*j/k))
		}
	}
	return []speaker.Note{speaker.Synth(out)}
}
