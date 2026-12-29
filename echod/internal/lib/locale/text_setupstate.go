package locale

// The setup page's words for a state it did not name before (feature/setup): the shut window a Home
// Assistant can add the device in, and the help while Home Assistant is away on a card that is shut.
// Added to the tables from here. Only English and German are written; the other languages show the
// English until somebody who speaks them has translated it.
func init() {
	for key, texts := range map[string]struct{ en, de string }{
		"web_page_adopt_closed_d": {
			en: "<strong>Closed.</strong> After a restart, only a device with no key opens this window by itself, for %d minutes.",
			de: "<strong>Geschlossen.</strong> Nach einem Neustart öffnet nur ein Gerät ohne Schlüssel dieses Fenster von selbst, für %d Minuten.",
		},
		"web_brain_away_on":  {en: "Away help on", de: "Hilfe ohne Home Assistant an"},
		"web_brain_away_off": {en: "Away help off", de: "Hilfe ohne Home Assistant aus"},
	} {
		uiEnglish[key] = texts.en
		for lang, catalog := range uiTranslations {
			catalog[key] = texts.en
			if lang == "de" {
				catalog[key] = texts.de
			}
		}
	}
}
