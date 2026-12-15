//go:build spot

package display

// addonSourceRows is none: the Spot's round screen has no page of add-on sources; its setup page does.
func addonSourceRows() []settingRow { return nil }
