package locale

// The setup page's card for grouping entities in Home Assistant, added to the tables from here so that
// they are left as they are. "alarms and timers" and "system" are the sub-devices' names as the device
// sends them, the same in every language.

// entityGroupsNote stands in for the languages that have not translated the note yet.
const entityGroupsNote = "Alarm, timer and system entries appear in Home Assistant under two devices of their own. IDs and history stay; what ready-made automations (blueprints) need stays here. Saving reconnects the device briefly. Turning it off brings everything back."

func init() {
	for key, texts := range map[string]map[string]string{
		"web_page_entity_groups": {
			"en":          "Grouping in Home Assistant",
			"ca":          "Agrupació a Home Assistant",
			"ca-valencia": "Agrupació en Home Assistant",
			"es":          "Agrupación en Home Assistant",
			"fr":          "Regroupement dans Home Assistant",
			"gl":          "Agrupación en Home Assistant",
			"it":          "Raggruppamento in Home Assistant",
			"nl":          "Groeperen in Home Assistant",
			"ja":          "Home Assistantでのグループ分け",
			"de":          "Gruppierung in Home Assistant",
			"ro":          "Grupare în Home Assistant",
			"tr":          "Home Assistant'ta gruplama",
			"pl":          "Grupowanie w Home Assistant",
		},
		"web_page_entity_groups_on": {
			"en":          "List alarm, timer and system entities on devices of their own",
			"ca":          "Mostra les entitats d'alarmes, temporitzadors i sistema en dispositius propis",
			"ca-valencia": "Mostra les entitats d'alarmes, temporitzadors i sistema en dispositius propis",
			"es":          "Mostrar las entidades de alarmas, temporizadores y sistema en dispositivos propios",
			"fr":          "Placer les entités d'alarmes, de minuteurs et de système sur des appareils à part",
			"gl":          "Amosar as entidades de alarmas, temporizadores e sistema en dispositivos propios",
			"it":          "Elenca le entità di sveglie, timer e sistema su dispositivi separati",
			"nl":          "Entiteiten voor wekkers, timers en systeem op eigen apparaten zetten",
			"ja":          "アラーム・タイマーとシステムのエンティティを専用のデバイスに表示する",
			"de":          "Wecker-, Timer- und Systementitäten auf eigenen Geräten führen",
			"ro":          "Afișează entitățile de alarme, cronometre și sistem pe dispozitive separate",
			"tr":          "Alarm, zamanlayıcı ve sistem varlıklarını ayrı cihazlarda listele",
			"pl":          "Pokazuj encje alarmów, minutników i systemu na osobnych urządzeniach",
		},
		"web_page_entity_groups_note": {
			"en":          entityGroupsNote,
			"ca":          entityGroupsNote,
			"ca-valencia": entityGroupsNote,
			"es":          entityGroupsNote,
			"fr":          entityGroupsNote,
			"gl":          entityGroupsNote,
			"it":          entityGroupsNote,
			"nl":          entityGroupsNote,
			"ja":          entityGroupsNote,
			"de":          "Einträge für Wecker, Timer und System erscheinen in Home Assistant unter zwei eigenen Geräten. Kennungen und Verlauf bleiben; was fertige Vorlagen (Blueprints) brauchen, bleibt hier. Beim Speichern verbindet sich das Gerät kurz neu. Ausschalten holt alles zurück.",
			"ro":          entityGroupsNote,
			"tr":          entityGroupsNote,
			"pl":          entityGroupsNote,
		},
		"web_page_entity_groups_areas": {
			"en":          "Actions that target an area no longer reach a moved entity until you give those two devices an area in Home Assistant.",
			"ca":          "Les accions dirigides a una àrea deixen d'arribar a les entitats mogudes fins que assignes una àrea a aquests dos dispositius a Home Assistant.",
			"ca-valencia": "Les accions dirigides a una àrea deixen d'arribar a les entitats mogudes fins que assignes una àrea a estos dos dispositius en Home Assistant.",
			"es":          "Las acciones dirigidas a un área dejan de llegar a las entidades movidas hasta que asignes un área a esos dos dispositivos en Home Assistant.",
			"fr":          "Les actions qui visent une pièce n'atteignent plus les entités déplacées tant que vous n'avez pas attribué une pièce à ces deux appareils dans Home Assistant.",
			"gl":          "As accións dirixidas a unha área deixan de chegar ás entidades movidas ata que lles asignes unha área a eses dous dispositivos en Home Assistant.",
			"it":          "Le azioni rivolte a un'area non raggiungono più le entità spostate finché non assegni un'area a quei due dispositivi in Home Assistant.",
			"nl":          "Acties die op een ruimte gericht zijn, bereiken een verplaatste entiteit niet meer totdat je die twee apparaten in Home Assistant een ruimte geeft.",
			"ja":          "エリアを対象にしたアクションは、Home Assistantでこの2つのデバイスにエリアを設定するまで、移動したエンティティに届かなくなります。",
			"de":          "Aktionen, die auf einen Bereich zielen, erreichen eine verschobene Entität erst wieder, wenn du den beiden Geräten in Home Assistant einen Bereich gibst.",
			"ro":          "Acțiunile care vizează o zonă nu mai ajung la entitățile mutate până nu atribui o zonă celor două dispozitive în Home Assistant.",
			"tr":          "Bir alanı hedefleyen eylemler, Home Assistant'ta bu iki cihaza bir alan atayana kadar taşınan varlıklara ulaşmaz.",
			"pl":          "Akcje kierowane na obszar nie docierają do przeniesionych encji, dopóki nie przypiszesz obszaru tym dwóm urządzeniom w Home Assistant.",
		},
		"web_page_entity_groups_older": {
			"en":          "Warning: turn this off before going back to older firmware. Otherwise Home Assistant deletes the moved entries, including your changes.",
			"ca":          "Desactiva-ho abans de tornar a una versió sense aquest ajust. Si no, Home Assistant elimina les entrades de les entitats mogudes, amb els teus canvis.",
			"ca-valencia": "Desactiva-ho abans de tornar a una versió sense este ajust. Si no, Home Assistant elimina les entrades de les entitats mogudes, amb els teus canvis.",
			"es":          "Desactívalo antes de volver a una versión sin este ajuste. Si no, Home Assistant elimina las entradas de las entidades movidas, con tus cambios.",
			"fr":          "Désactivez ce réglage avant de revenir à une version qui ne l'a pas. Sinon Home Assistant supprime les entrées des entités déplacées, avec vos modifications.",
			"gl":          "Desactívao antes de volver a unha versión sen este axuste. Se non, Home Assistant elimina as entradas das entidades movidas, cos teus cambios.",
			"it":          "Disattiva questa opzione prima di tornare a una versione che non ce l'ha. Altrimenti Home Assistant rimuove le voci delle entità spostate, con le tue modifiche.",
			"nl":          "Zet dit uit voordat je teruggaat naar een versie zonder deze instelling. Anders verwijdert Home Assistant de vermeldingen van de verplaatste entiteiten, met je aanpassingen.",
			"ja":          "この設定がないバージョンに戻す前にオフにしてください。オフにしないと、Home Assistantは移動したエンティティの登録を、加えた変更ごと削除します。",
			"de":          "Achtung: Vor dem Zurückwechseln auf eine ältere Firmware erst ausschalten. Sonst löscht Home Assistant die verschobenen Einträge samt deinen Änderungen.",
			"ro":          "Oprește opțiunea înainte de a reveni la o versiune care nu o are. Altfel Home Assistant șterge intrările entităților mutate, împreună cu modificările tale.",
			"tr":          "Bu ayarın bulunmadığı bir sürüme dönmeden önce bunu kapatın. Aksi halde Home Assistant taşınan varlıkların kayıtlarını, yaptığınız değişikliklerle birlikte siler.",
			"pl":          "Wyłącz to przed powrotem do wersji bez tego ustawienia. W przeciwnym razie Home Assistant usunie wpisy przeniesionych encji razem z Twoimi zmianami.",
		},
	} {
		for lang, text := range texts {
			if lang == "en" {
				uiEnglish[key] = text
				continue
			}
			uiTranslations[lang][key] = text
		}
	}
}
