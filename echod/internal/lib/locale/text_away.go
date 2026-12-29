package locale

// The words for the help while Home Assistant is away (feature/voice, away.go), added to the tables from
// here so that they are left as they are.
func init() {
	for key, texts := range map[string]map[string]string{
		"web_brain_away": {
			"en":          "Help when Home Assistant is away",
			"ca":          "Ajuda quan Home Assistant no hi és",
			"ca-valencia": "Ajuda quan Home Assistant no està",
			"es":          "Ayudar cuando falta Home Assistant",
			"fr":          "Aider quand Home Assistant est absent",
			"gl":          "Axudar cando falta Home Assistant",
			"it":          "Aiuto quando Home Assistant non c'è",
			"nl":          "Helpen als Home Assistant weg is",
			"ja":          "Home Assistantがないときに知らせる",
			"de":          "Helfen, wenn Home Assistant fehlt",
			"ro":          "Ajutor când Home Assistant lipsește",
			"tr":          "Home Assistant yokken yardım et",
			"pl":          "Pomagaj, gdy brakuje Home Assistant",
		},
		"web_brain_away_note": {
			"en":          "On: once Home Assistant has been gone for two minutes, the device says after the wake word that it cannot be reached. If you chose your own word models for louder and quieter, they work for ten more seconds. Off: the wake word only gets the usual failure sound, and louder and quieter are not listened for after it.",
			"ca":          "Llavors una paraula d'activació diu que no es pot arribar a Home Assistant, quan fa dos minuts que no hi és, i les paraules per apujar i abaixar el volum, si n'hi ha, funcionen durant deu segons després.",
			"ca-valencia": "Llavors una paraula d'activació diu que no es pot arribar a Home Assistant, quan fa dos minuts que no està, i les paraules per a pujar i baixar el volum, si n'hi ha, funcionen durant deu segons després.",
			"es":          "Entonces una palabra de activación avisa de que no se puede llegar a Home Assistant, cuando lleva dos minutos sin estar, y las palabras para subir y bajar el volumen, si las hay, funcionan durante los diez segundos siguientes.",
			"fr":          "Un mot d'activation annonce alors que Home Assistant est injoignable, une fois qu'il est absent depuis deux minutes, et les mots pour monter et baisser le volume, s'ils sont choisis, fonctionnent pendant les dix secondes qui suivent.",
			"gl":          "Entón unha palabra de activación avisa de que non se pode chegar a Home Assistant, cando leva dous minutos sen estar, e as palabras para subir e baixar o volume, se as hai, funcionan durante os dez segundos seguintes.",
			"it":          "Allora una parola di attivazione avvisa che Home Assistant non è raggiungibile, quando manca da due minuti, e le parole per alzare e abbassare il volume, se scelte, funzionano nei dieci secondi successivi.",
			"nl":          "Een wekwoord zegt dan dat Home Assistant niet bereikbaar is, als het twee minuten weg is, en de woorden voor harder en zachter, als die gekozen zijn, werken nog tien seconden daarna.",
			"ja":          "Home Assistantが2分間つながらないと、ウェイクワードに対して接続できないことを知らせます。音量を上げる・下げる言葉を選んでいれば、その後10秒間使えます。",
			"de":          "An: Fehlt Home Assistant seit zwei Minuten, sagt das Gerät nach dem Weckwort, dass es nicht erreichbar ist. Hast du eigene Wortmodelle für lauter und leiser gewählt, gelten sie noch zehn Sekunden. Aus: Nach dem Weckwort kommt nur der gewohnte Fehlerton, und lauter und leiser werden danach nicht gehört.",
			"ro":          "Atunci un cuvânt de activare spune că Home Assistant nu poate fi contactat, după ce lipsește de două minute, iar cuvintele pentru mai tare și mai încet, dacă sunt alese, funcționează încă zece secunde.",
			"tr":          "Home Assistant iki dakikadır yoksa uyandırma sözcüğü ona ulaşılamadığını söyler; seçildiyse ses açma ve kısma sözcükleri de ardından on saniye boyunca çalışır.",
			"pl":          "Słowo budzące mówi wtedy, że nie można połączyć się z Home Assistant, gdy brakuje go od dwóch minut, a słowa głośniej i ciszej, jeśli są wybrane, działają jeszcze przez dziesięć sekund.",
		},
		"web_sounds_no_home": {
			"en":          "Home Assistant away",
			"ca":          "Sense Home Assistant",
			"ca-valencia": "Sense Home Assistant",
			"es":          "Sin Home Assistant",
			"fr":          "Home Assistant absent",
			"gl":          "Sen Home Assistant",
			"it":          "Home Assistant assente",
			"nl":          "Home Assistant weg",
			"ja":          "Home Assistantに接続できない",
			"de":          "Home Assistant fehlt",
			"ro":          "Fără Home Assistant",
			"tr":          "Home Assistant yok",
			"pl":          "Brak Home Assistant",
		},
		"web_sounds_no_home_when": {
			"en":          "After a wake word while Home Assistant cannot be reached",
			"ca":          "Després d'una paraula d'activació quan no es pot arribar a Home Assistant",
			"ca-valencia": "Després d'una paraula d'activació quan no es pot arribar a Home Assistant",
			"es":          "Tras una palabra de activación cuando no se puede llegar a Home Assistant",
			"fr":          "Après un mot d'activation quand Home Assistant est injoignable",
			"gl":          "Tras unha palabra de activación cando non se pode chegar a Home Assistant",
			"it":          "Dopo una parola di attivazione quando Home Assistant non è raggiungibile",
			"nl":          "Na een wekwoord als Home Assistant niet bereikbaar is",
			"ja":          "Home Assistantに接続できないときのウェイクワードの後",
			"de":          "Nach einem Weckwort, wenn Home Assistant nicht erreichbar ist",
			"ro":          "După un cuvânt de activare când Home Assistant nu poate fi contactat",
			"tr":          "Home Assistant'a ulaşılamazken uyandırma sözcüğünden sonra",
			"pl":          "Po słowie budzącym, gdy nie można połączyć się z Home Assistant",
		},
	} {
		for lang, text := range texts {
			if lang == "en" {
				uiEnglish[key] = text
			} else {
				uiTranslations[lang][key] = text
			}
		}
	}
}
