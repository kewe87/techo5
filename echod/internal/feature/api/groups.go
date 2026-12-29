package api

import (
	"reflect"

	esphome "github.com/ygelfand/go-esphome-device"

	"github.com/HuskerMinion/techo5/echod/internal/component"
)

// With config.EntityGroups on, the alarm and timer entities and the system ones are listed on two
// sub-devices of their own instead of on the device itself, to shorten its page (techo5#1234). Home
// Assistant keeps an entity's id and history through such a move as long as neither its object id nor its
// name changes with it, so only the sub-device does.
//
// What stays on the device itself, whatever the setting, is what blueprints and Music Assistant look for
// there with device_entities(): Stop alarm or timer, the sounding sensors, the sleep timer, the phone and
// its Answer and Hang up buttons, night mode, the media player and the assist satellite. None of those may
// be added below.

// groupedObjects are the entities that move, by object id, and the sub-device each one moves to.
var groupedObjects = func() map[string]uint32 {
	m := map[string]uint32{}
	for device, objects := range map[uint32][]string{
		component.DeviceAlarms: {
			// feature/alarm
			"alarm_sound", "alarm_words", "alarm_gets_louder", "alarm_ring_length", "ring_volume",
			"alarm_snooze", "alarm_snooze_length", "alarms_on", "next_alarm", "next_scheduled_alarm",
			"wake_light_minutes", "wake_light_brightness", "wake_light_color",
			// feature/timer
			"timers", "next_timer", "next_timer_ends",
			// feature/ring
			"missed_ring", "sounding_what",
		},
		component.DeviceSystem: {
			// feature/security, feature/setup, feature/share, feature/remote
			"ssh", "setup_page", "setup_https", "setup_https_state", "setup_tailnet_only", "setup_remote",
			"setup_let_in", "setup_asking", "settings_sharing", "remote_api",
			// feature/firmware
			"update_channel", "check_for_updates", "update_status", "update_outcome", "update_automatically",
			"roll_back", "other_slot", "update_notice", "update_resume", "update_cancel",
			"update_consent_installer_only", "update_consent_usb_only",
			"remove_fire_os_voice_prompts", "remove_fire_os_voice_prompts_yes",
			// the network: feature/diag, feature/wifiband, feature/wifiquiet, feature/tailscale
			"ip_address", "wifi_signal", "wifi_received", "wifi_sent", "wifi_prefer_5ghz",
			"wifi_quiet_hours", "wifi_quiet_hours_start", "wifi_quiet_hours_end", "tailscale", "tailscale_status",
			// feature/diag
			"cpu_temperature", "radio_temperature", "board_temperature", "cpu_cores", "cpu_cores_online",
			"min_cores", "load_average", "cpu_usage", "memory_available", "free_space", "cached_data",
			"purge_cache", "flash_life_used", "flash_spare_blocks", "flash_data_written", "filesystem_errors",
			"check_filesystem", "last_boot", "last_boot_reason", "boot_image_update", "metrics_interval",
			"insecure_tls", "remote_adb", "hardware_color", "security_check",
		},
	} {
		for _, o := range objects {
			m[o] = device
		}
	}
	return m
}()

// Group puts the entities in groupedObjects where the setting has them: on their sub-device when on, back
// on the device itself when off. It returns ents. An entity something else put on a sub-device stays there.
//
// It writes into the entities, so it is for the moments when no connection is reading them: at start, and
// between two spells of serving (list). Home Assistant reads the list once per connection, so a change of
// the setting reconnects (component.Relist, then component.Reconnect).
func Group(ents []esphome.Entity, on bool) []esphome.Entity {
	for _, e := range ents {
		b := baseOf(e)
		if b == nil {
			continue
		}
		device, ok := groupedObjects[b.ObjectID]
		switch {
		case !ok:
		case on && b.DeviceID == 0:
			b.DeviceID = device
		case !on && b.DeviceID == device:
			b.DeviceID = 0
		}
	}
	return ents
}

// baseOf is an entity's Base, to be written to; nil for one that has none. As deviceOf, which reads it.
func baseOf(e esphome.Entity) *esphome.Base {
	v := reflect.ValueOf(e)
	for v.Kind() == reflect.Pointer || v.Kind() == reflect.Interface {
		if v.IsNil() {
			return nil
		}
		v = v.Elem()
	}
	if v.Kind() != reflect.Struct {
		return nil
	}
	if b := v.FieldByName("Base"); b.IsValid() && b.CanAddr() && b.Type() == reflect.TypeOf(esphome.Base{}) {
		return b.Addr().Interface().(*esphome.Base)
	}
	return nil
}
