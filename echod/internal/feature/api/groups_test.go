package api

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	esphome "github.com/ygelfand/go-esphome-device"

	"github.com/HuskerMinion/techo5/echod/internal/component"
	"github.com/HuskerMinion/techo5/echod/internal/config"
	"github.com/HuskerMinion/techo5/echod/internal/feature/wakeword"
)

// The two sub-devices have ids of their own: none another sub-device has, none among the assistant slots,
// and neither is about listening.
func TestGroupDeviceIDsAreUnique(t *testing.T) {
	ids := []uint32{0, component.DeviceRing, component.DeviceMicrophone, component.DevicePlayback,
		component.DeviceTessera, component.DeviceAlarms, component.DeviceSystem}
	for slot := range wakeword.Slots {
		ids = append(ids, component.AssistantDevice(slot))
	}
	slices.Sort(ids)
	if n := len(slices.Compact(slices.Clone(ids))); n != len(ids) {
		t.Errorf("sub-device ids are not unique: %v", ids)
	}
	for _, id := range []uint32{component.DeviceAlarms, component.DeviceSystem} {
		if listeningDevice(id) {
			t.Errorf("sub-device %d is taken for a listening one", id)
		}
	}
}

// What blueprints and Music Assistant look for on the device itself never moves.
func TestWhatStaysOnTheDeviceIsNotGrouped(t *testing.T) {
	// night mode is screen_night_mode here, switch.<name>_night_mode in Home Assistant.
	stays := []string{"alarm_stop", "sounding", "alarm_sounding", "timer_sounding", "sleep_timer",
		"phone", "phone_answer", "phone_hangup", "screen_night_mode", "speaker"}
	for _, o := range stays {
		if _, ok := groupedObjects[o]; ok {
			t.Errorf("%s is grouped, and has to stay on the device", o)
		}
	}
	for o := range groupedObjects {
		if strings.HasSuffix(o, "_sounding") || strings.HasSuffix(o, "_phone") || strings.HasSuffix(o, "_night_mode") {
			t.Errorf("%s is grouped, and has to stay on the device", o)
		}
		if listening(o) {
			t.Errorf("%s is about listening: a device without microphones does not list it", o)
		}
	}
}

// Every object id in the table is one some feature gives an entity. Read from the sources of every
// build, since no one build has them all.
func TestEveryGroupedObjectExists(t *testing.T) {
	// The features' helpers that take an entity's object id first.
	helpers := map[string]bool{"sw": true, "rate": true, "temp": true, "count": true, "button": true, "imageButton": true}
	found := map[string]bool{}
	keep := func(e ast.Expr) {
		if b, ok := e.(*ast.BasicLit); ok && b.Kind == token.STRING {
			if s, err := strconv.Unquote(b.Value); err == nil {
				found[s] = true
			}
		}
	}
	err := filepath.WalkDir("..", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		f, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			return err
		}
		ast.Inspect(f, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.KeyValueExpr:
				if k, ok := n.Key.(*ast.Ident); ok && k.Name == "ObjectID" {
					keep(n.Value)
				}
			case *ast.CallExpr:
				if fn, ok := n.Fun.(*ast.Ident); ok && helpers[fn.Name] && len(n.Args) > 0 {
					keep(n.Args[0])
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for o := range groupedObjects {
		if !found[o] {
			t.Errorf("%s is grouped, and no feature has an entity of that object id", o)
		}
	}
}

// Grouping changes the sub-device and nothing else, there and back, and leaves alone what something else
// put on a sub-device.
func TestGroupMovesAndMovesBack(t *testing.T) {
	alarm := &esphome.Select{Base: esphome.Base{ObjectID: "alarm_sound", Name: "Alarm sound"}}
	ssh := &esphome.Switch{Base: esphome.Base{ObjectID: "ssh", Name: "SSH"}}
	stop := &esphome.Button{Base: esphome.Base{ObjectID: "alarm_stop", Name: "Stop alarm or timer"}}
	elsewhere := &esphome.Sensor{Base: esphome.Base{ObjectID: "cpu_usage", Name: "CPU usage", DeviceID: component.DevicePlayback}}
	ents := []esphome.Entity{alarm, ssh, stop, elsewhere}

	for _, step := range []struct {
		on        bool
		alarm     uint32
		system    uint32
		saidTwice bool
	}{
		{on: false},
		{on: true, alarm: component.DeviceAlarms, system: component.DeviceSystem, saidTwice: true},
		{on: false, saidTwice: true},
	} {
		Group(ents, step.on)
		if step.saidTwice {
			Group(ents, step.on)
		}
		got := []uint32{alarm.DeviceID, ssh.DeviceID, stop.DeviceID, elsewhere.DeviceID}
		if want := []uint32{step.alarm, step.system, 0, component.DevicePlayback}; !slices.Equal(got, want) {
			t.Errorf("on=%v: sub-devices %v, want %v", step.on, got, want)
		}
		for e, want := range map[*esphome.Base][2]string{
			&alarm.Base: {"alarm_sound", "Alarm sound"}, &ssh.Base: {"ssh", "SSH"},
		} {
			if e.ObjectID != want[0] || e.Name != want[1] {
				t.Errorf("on=%v: %s %q became %s %q", step.on, want[0], want[1], e.ObjectID, e.Name)
			}
		}
	}
}

// Both sub-devices are declared with the setting off as with it on: one that stopped being declared would
// be removed from Home Assistant, with the user's changes to it.
func TestGroupSubDevicesAreAlwaysDeclared(t *testing.T) {
	config.Use(filepath.Join(t.TempDir(), "state.json"))
	for _, on := range []bool{false, true, false} {
		if err := config.Set().EntityGroups().On(on); err != nil {
			t.Fatal(err)
		}
		got := map[uint32]string{}
		for _, d := range subDevices("Kitchen") {
			got[d.ID] = d.Name
		}
		if got[component.DeviceAlarms] != "Kitchen alarms and timers" || got[component.DeviceSystem] != "Kitchen system" {
			t.Errorf("on=%v: sub-devices %v", on, got)
		}
	}
}

// entitiesFixture is a component with one entity of the table, for what list() does with the setting.
type entitiesFixture struct{ e *esphome.Sensor }

func (entitiesFixture) Name() string                 { return "entity groups test" }
func (f entitiesFixture) Entities() []esphome.Entity { return []esphome.Entity{f.e} }

// The setting is read each time the entity list is: that is what a change of it has happen.
func TestListFollowsTheSetting(t *testing.T) {
	config.Use(filepath.Join(t.TempDir(), "state.json"))
	sensor := &esphome.Sensor{Base: esphome.Base{ObjectID: "flash_life_used", Name: "Flash life used"}}
	component.Register(component.Device, entitiesFixture{sensor})

	a := &API{replies: newReplies()}
	for _, on := range []bool{false, true, false} {
		if err := config.Set().EntityGroups().On(on); err != nil {
			t.Fatal(err)
		}
		if err := a.list(); err != nil {
			t.Fatal(err)
		}
		want := uint32(0)
		if on {
			want = component.DeviceSystem
		}
		if sensor.DeviceID != want {
			t.Errorf("on=%v: on sub-device %d, want %d", on, sensor.DeviceID, want)
		}
	}
}
