package all

import (
	"reflect"
	"testing"

	esphome "github.com/ygelfand/go-esphome-device"

	"github.com/HuskerMinion/techo5/echod/internal/component"
	"github.com/HuskerMinion/techo5/echod/internal/feature/api"
)

// On this build's own entities: grouping them moves some and changes nothing Home Assistant matches them
// by (object id, name and the rest of the description), and turning it off again puts every one back where
// it was.
func TestEntityGroupsOnThisBuild(t *testing.T) {
	ents := component.Default().Entities()
	t.Cleanup(func() { api.Group(ents, false) })

	on := func() []uint32 {
		out := make([]uint32, len(ents))
		for i, e := range ents {
			out[i] = uint32(reflect.ValueOf(e).Elem().FieldByName("DeviceID").Uint())
		}
		return out
	}
	described := func() []esphome.Description {
		list := esphome.NewEntities()
		for _, e := range ents {
			_ = list.Add(e) // a key another has is left out, as in the daemon
		}
		return list.Descriptions()
	}

	before, was := on(), described()
	api.Group(ents, false)
	if !reflect.DeepEqual(before, on()) {
		t.Error("off moved an entity from where the features put it")
	}

	api.Group(ents, true)
	moved := map[uint32]int{}
	for i, id := range on() {
		if id == before[i] {
			continue
		}
		if before[i] != 0 {
			t.Errorf("%s moved from sub-device %d, not from the device itself", ents[i].Object(), before[i])
		}
		moved[id]++
	}
	if moved[component.DeviceAlarms] == 0 || moved[component.DeviceSystem] == 0 || len(moved) != 2 {
		t.Errorf("moved by sub-device: %v", moved)
	}
	if !reflect.DeepEqual(was, described()) {
		t.Error("grouping changed what the entities say about themselves")
	}
	t.Logf("moved: %d to alarms and timers, %d to system, of %d entities",
		moved[component.DeviceAlarms], moved[component.DeviceSystem], len(ents))

	api.Group(ents, false)
	if !reflect.DeepEqual(before, on()) {
		t.Error("off did not put every entity back")
	}
}
