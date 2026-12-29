package setup

import (
	"fmt"
	"net/http"

	"github.com/HuskerMinion/techo5/echod/internal/component"
	"github.com/HuskerMinion/techo5/echod/internal/config"
)

// entityGroupsSection is whether Home Assistant lists the alarm, timer and system entities on two
// sub-devices of their own (config.EntityGroups, feature/api groups.go).
func entityGroupsSection(w http.ResponseWriter, token string) {
	on := config.Get().EntityGroups.On
	sectionOpen(w, "entitygroups", tr("web_page_entity_groups"), onOff(on))
	fmt.Fprint(w, `<form method="post" action="/setup/save">`)
	hidden(w, token, "entitygroups")
	checked := ""
	if on {
		checked = " checked"
	}
	fmt.Fprintf(w, `<p style="margin:0"><label><input type="checkbox" name="on" value="1"%s>
	  %s</label></p>
	 <p class="note">%s</p>
	 <p class="note">%s</p>
	 <p class="bad">%s</p>
	 <p><button type="submit">%s</button></p></form>`, checked, tr("web_page_entity_groups_on"),
		tr("web_page_entity_groups_note"), tr("web_page_entity_groups_areas"), tr("web_page_entity_groups_older"), tr("web_save"))
	sectionClose(w)
}

// saveEntityGroups saves the choice and, when it changed, has Home Assistant read the entity list again:
// it does that once per connection, so the device drops the ones it has, moves the entities while none is
// reading them, and serves again.
func saveEntityGroups(r *http.Request) (problem string) {
	on := r.PostFormValue("on") != ""
	if on == config.Get().EntityGroups.On {
		return ""
	}
	if err := config.Set().EntityGroups().On(on); err != nil {
		return trf("web_page_could_not_save_it_s", err.Error())
	}
	component.Relist.Emit(struct{}{})
	component.Reconnect.Emit(struct{}{})
	return ""
}
