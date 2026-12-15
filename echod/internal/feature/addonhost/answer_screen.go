//go:build !dot

package addonhost

import (
	esphome "github.com/ygelfand/go-esphome-device"

	"github.com/HuskerMinion/techo5/echod/internal/component"
	"github.com/HuskerMinion/techo5/echod/internal/feature/addons"
)

func init() {
	if addons.Here {
		component.Register(component.Network, &answerAction{show: Get().answers.show}, component.Order(99))
	}
}

// answerAction is the show_entities action, on the devices with a screen: the host itself is on every
// device, and a Dot has nothing to show entities on.
type answerAction struct {
	show func(entities, turn string, seconds int) error
}

func (*answerAction) Name() string { return "entities to show" }

// Actions: Home Assistant requires every argument on every call, so this list is fixed for good.
func (a *answerAction) Actions() []*esphome.Action {
	return []*esphome.Action{{
		Name: "show_entities",
		Args: []esphome.Arg{
			{Name: "entity_ids", Type: esphome.ArgString},
			{Name: "turn", Type: esphome.ArgString},
			{Name: "seconds", Type: esphome.ArgInt},
		},
		Run: func(c esphome.Call) (any, error) {
			return nil, a.show(c.String("entity_ids"), c.String("turn"), c.Int("seconds"))
		},
	}}
}
