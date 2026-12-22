//go:build !dot

package addonhost

import (
	"github.com/HuskerMinion/techo5/echod/internal/component"
	"github.com/HuskerMinion/techo5/echod/internal/feature/addons"
)

func init() {
	show := func(string, string, int) error { return nil } // a build without add-ons takes it and does nothing
	if addons.Here {
		show = Get().answers.show
	}
	component.Register(component.Network, &answerAction{show: show}, component.Order(99))
}
