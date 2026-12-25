//go:build linux

package rescue

// The page's words, in English and German. They are here rather than among the daemon's catalogs
// (internal/locale), which would bring every language's file into a program that has to stay small.
const (
	en = iota
	de
)

// say is a key's words in a language, or the key where there are none, which a test keeps from happening.
func say(lang int, key string) string {
	if w, ok := words[key]; ok {
		return w[lang]
	}
	return key
}

// words name no product: this system starts whatever firmware the device has.
var words = map[string][2]string{
	"intro": {
		"This is a small second system on the device. It is here to get the firmware running again, and it changes nothing by itself.",
		"Das ist ein kleines zweites System auf dem Gerät. Es hilft, die Firmware wieder zum Laufen zu bringen, und ändert von sich aus nichts.",
	},
	"state": {"State", "Zustand"},

	string(ReasonAsked): {
		"The rescue system was asked for while the device was running normally.",
		"Das Rettungssystem wurde im normalen Betrieb angefordert.",
	},
	string(ReasonTries): {
		"The firmware did not start properly several times in a row.",
		"Die Firmware ist mehrmals hintereinander nicht richtig gestartet.",
	},
	string(ReasonNoSystem): {
		"No system was found that can be started. It is missing or damaged, or its storage could not be read just then.",
		"Kein startbares System gefunden. Es fehlt oder ist beschädigt, oder sein Speicher war gerade nicht lesbar.",
	},
	string(ReasonNoImage): {
		"The firmware's boot image is missing or damaged.",
		"Das Boot-Image der Firmware fehlt oder ist beschädigt.",
	},
	string(ReasonUnread): {
		"The firmware's boot partition cannot be read.",
		"Die Boot-Partition der Firmware lässt sich nicht lesen.",
	},
	string(ReasonNoPrev): {
		"A new boot image did not start, and there is no earlier one to go back to.",
		"Ein neues Boot-Image ist nicht gestartet, und es gibt kein früheres, zu dem das Gerät zurückkehren kann.",
	},
	string(ReasonMisc): {
		"The device could not read how its last starts went.",
		"Das Gerät konnte nicht lesen, wie die letzten Starts verlaufen sind.",
	},
	string(ReasonWrite): {
		"The device could not go back to a normal start: writing to its storage failed.",
		"Das Gerät konnte nicht zum normalen Start zurückkehren: Das Schreiben in den Speicher ist fehlgeschlagen.",
	},

	string(ReasonFixed): {
		"Something was repaired. Start the device normally to see whether that was it.",
		"Es wurde etwas repariert. Starte das Gerät normal, um zu sehen, ob es das war.",
	},

	"sign_in":       {"Sign in", "Anmelden"},
	"sign_out":      {"Sign out", "Abmelden"},
	"sign_in_first": {"Please sign in first.", "Bitte zuerst anmelden."},
	"password":      {"Rescue password", "Rettungspasswort"},
	"password_where": {
		"It is the same password as for the device's own Wi-Fi network. It was saved in a file on the computer the rescue system was set up with.",
		"Es ist dasselbe Passwort wie für das eigene WLAN des Geräts. Beim Einrichten des Rettungssystems wurde es in einer Datei auf dem Computer gespeichert, mit dem es eingerichtet wurde.",
	},
	"password_wait": {
		"After five wrong passwords there is a wait of 30 seconds, and it gets longer each time, up to 15 minutes.",
		"Nach fünf falschen Passwörtern gibt es 30 Sekunden Wartezeit. Sie wird jedes Mal länger, bis höchstens 15 Minuten.",
	},
	"browser": {
		"Did your phone open this page by itself? That window often cannot choose files. Open this address in your browser instead:",
		"Hat dein Handy diese Seite von selbst geöffnet? Dieses Fenster kann oft keine Dateien auswählen. Öffne dann diese Adresse in deinem Browser:",
	},
	"details": {"Details", "Einzelheiten"},

	"first": {"Try this first", "Zuerst das versuchen"},
	"more":  {"More options", "Weitere Möglichkeiten"},
	"first_restart": {
		"Start the device normally. If the firmware does not start, the device comes back here.",
		"Starte das Gerät normal. Startet die Firmware nicht, kommt das Gerät hierher zurück.",
	},
	"first_system": {
		"Download the newest system. It replaces the part that is most often the cause when the firmware no longer starts. You are asked once more before it is installed.",
		"Lade das neueste System. Es ersetzt den Teil, an dem es meistens liegt, wenn die Firmware nicht mehr startet. Vor dem Installieren wird noch einmal gefragt.",
	},
	"first_boot": {
		"Download the newest boot image. The firmware cannot start without one that works. You are asked once more before it is installed.",
		"Lade das neueste Boot-Image. Ohne ein funktionierendes kann die Firmware nicht starten. Vor dem Installieren wird noch einmal gefragt.",
	},
	"first_prev": {
		"The boot image from before the last change is still on the device. Put it back, and then start the device normally. This works without the internet.",
		"Das Boot-Image von vor der letzten Änderung ist noch auf dem Gerät. Spiele es zurück und starte das Gerät danach normal. Dafür ist kein Internet nötig.",
	},
	"first_slot": {
		"There is a second system on the device that was fine the last time. Switch to it, and then start the device normally. This works without the internet.",
		"Auf dem Gerät liegt ein zweites System, das zuletzt in Ordnung war. Wechsle dorthin und starte das Gerät danach normal. Dafür ist kein Internet nötig.",
	},
	"first_wifi": {
		"The device has no internet right now. Connect it to your Wi-Fi, and it can download the firmware itself. If that does not work, it opens its own network again.",
		"Das Gerät hat gerade kein Internet. Verbinde es mit deinem WLAN, dann kann es die Firmware selbst laden. Klappt das nicht, öffnet es wieder sein eigenes Netzwerk.",
	},
	"no_password": {
		"This rescue system was built without a password, so this page can change nothing. SSH and the USB console still work.",
		"Dieses Rettungssystem wurde ohne Passwort gebaut, deshalb kann diese Seite nichts ändern. SSH und die USB-Konsole funktionieren weiterhin.",
	},
	"err_password": {"That password is not right.", "Das Passwort stimmt nicht."},
	"err_wait": {
		"Too many wrong passwords. After some of them there is a wait, of 15 minutes at the most. You can try again in",
		"Zu viele falsche Passwörter. Nach einigen davon gibt es eine Wartezeit, höchstens 15 Minuten. Der nächste Versuch ist möglich in",
	},
	"err_wait_all": {
		"Many wrong passwords are coming from this network right now. Please try again in a few seconds.",
		"Aus diesem Netzwerk kommen gerade viele falsche Passwörter. Bitte in ein paar Sekunden noch einmal versuchen.",
	},
	"err_token": {"The page was out of date. Please try again.", "Die Seite war veraltet. Bitte noch einmal versuchen."},
	"busy":      {"Something is still running. Please wait for it to finish.", "Es läuft noch etwas. Bitte warten, bis es fertig ist."},
	"plug":      {"Please leave the device plugged in. This page updates by itself.", "Bitte das Gerät eingesteckt lassen. Die Seite aktualisiert sich von selbst."},

	"boot_image":  {"Boot image", "Boot-Image"},
	"image_ok":    {"whole", "vollständig"},
	"image_trial": {"new, on trial", "neu, auf Probe"},
	"image_none":  {"missing or damaged", "fehlt oder ist beschädigt"},
	"image_writing": {
		"is being written, do not unplug the device",
		"wird geschrieben, Gerät nicht ausstecken",
	},
	"slot":        {"System", "System"},
	"slot_good":   {"fine the last time", "zuletzt in Ordnung"},
	"slot_trial":  {"new, on trial", "neu, auf Probe"},
	"slot_bad":    {"did not start", "nicht gestartet"},
	"slot_none":   {"none", "keines"},
	"slot_active": {"starts next", "startet als nächstes"},
	"store_none":  {"the storage for systems cannot be read", "der Speicher für Systeme ist nicht lesbar"},
	"parts": {
		"The boot image is the small part the device starts with. The system is everything after that: the software you use.",
		"Das Boot-Image ist der kleine Teil, mit dem das Gerät startet. Das System ist alles danach: die Software, die du benutzt.",
	},
	"address":    {"This page", "Diese Seite"},
	"network":    {"Network", "Netzwerk"},
	"net_search": {"looking for a known Wi-Fi network", "sucht ein bekanntes WLAN"},
	"net_home":   {"on Wi-Fi", "im WLAN"},
	"net_ap":     {"the device's own Wi-Fi network is open", "das eigene WLAN des Geräts ist offen"},
	"net_none":   {"no Wi-Fi", "kein WLAN"},

	"restart":    {"Normal start", "Normaler Start"},
	"restart_go": {"Start normally", "Normal starten"},
	"restart_text": {
		"Restarts the device and gives the firmware a fresh set of tries. If it does not start, the device comes back here.",
		"Startet das Gerät neu und gibt der Firmware wieder alle Versuche. Startet sie nicht, kommt das Gerät hierher zurück.",
	},
	"restart_no_image": {
		"Not possible yet: the boot image has to be repaired first.",
		"Noch nicht möglich: Zuerst muss das Boot-Image repariert werden.",
	},
	"restarting": {
		"The device is restarting. If it starts normally, this page is gone for good.",
		"Das Gerät startet neu. Startet es normal, ist diese Seite danach nicht mehr erreichbar.",
	},

	"firmware": {"Install firmware", "Firmware installieren"},
	"firmware_text": {
		"Only signed firmware is taken. You are asked once more before anything is installed.",
		"Angenommen wird nur signierte Firmware. Vor dem Installieren wird noch einmal gefragt.",
	},

	"key": {"Your own key", "Eigener Schlüssel"},
	"key_text": {
		"For firmware you build and sign yourself. One public key of yours can count beside the built-in one, for uploaded files and links. The download of the newest version keeps to the built-in key.",
		"Für Firmware, die du selbst baust und signierst. Ein öffentlicher Schlüssel von dir kann zusätzlich zum eingebauten gelten, für hochgeladene Dateien und Links. Das Laden der neuesten Version bleibt beim eingebauten Schlüssel.",
	},
	"key_none": {"Only the built-in key counts now.", "Zurzeit gilt nur der eingebaute Schlüssel."},
	"key_active": {
		"A key of your own counts as well. Its fingerprint:",
		"Zusätzlich gilt ein eigener Schlüssel. Sein Fingerabdruck:",
	},
	"key_broken": {
		"What is stored as your own key cannot be used, so it is ignored. Remove it, or upload the key again.",
		"Was als eigener Schlüssel gespeichert ist, lässt sich nicht verwenden und wird ignoriert. Entferne es oder lade den Schlüssel neu hoch.",
	},
	"key_file": {"Public key (Ed25519)", "Öffentlicher Schlüssel (Ed25519)"},
	"key_how": {
		"A file with the key in base64, or as PEM (PUBLIC KEY). Never upload the private key. A new key counts only after the button on the device was pressed, and takes the place of the one before.",
		"Eine Datei mit dem Schlüssel als base64 oder als PEM (PUBLIC KEY). Niemals den privaten Schlüssel hochladen. Ein neuer Schlüssel gilt erst nach einem Tastendruck am Gerät und ersetzt den bisherigen.",
	},
	"key_go":     {"Upload key", "Schlüssel hochladen"},
	"key_remove": {"Remove your key", "Eigenen Schlüssel entfernen"},
	"key_press":  {"Press the button on the device", "Taste am Gerät drücken"},
	"key_press_text": {
		"Press the action button, the one with the dot. The ring is white while the device waits for it.",
		"Drücke die Aktionstaste, die mit dem Punkt. Der Ring leuchtet weiß, solange das Gerät darauf wartet.",
	},
	"key_print": {"Fingerprint", "Fingerabdruck"},
	"key_left":  {"Time left", "Restzeit"},
	"key_press_busy": {
		"Press the action button, the one with the dot. Something is running meanwhile, so the ring keeps showing that in orange, not white.",
		"Drücke die Aktionstaste, die mit dem Punkt. Gerade läuft etwas, deshalb zeigt der Ring weiter das an, in Orange statt Weiß.",
	},
	"key_command": {
		"This command prints your key's fingerprint on your computer. Run it where the key file is, with its name in place of key.pub. On Windows, type python instead of python3.",
		"Dieser Befehl zeigt den Fingerabdruck deines Schlüssels auf deinem Computer. Führe ihn dort aus, wo die Schlüsseldatei liegt, mit ihrem Namen anstelle von key.pub. Unter Windows python statt python3 eingeben.",
	},
	"key_press_warn": {
		"Press only if both fingerprints are the same. If they are not, do nothing: the key is forgotten by itself.",
		"Nur drücken, wenn beide Fingerabdrücke gleich sind. Wenn nicht, nichts tun: Der Schlüssel wird von selbst verworfen.",
	},
	"key_http": {
		"Do this over the device's own Wi-Fi network, with no other device in it. This page is not encrypted: on a shared network somebody could swap your key, and what you are shown as well.",
		"Mach das über das eigene WLAN des Geräts, ohne ein weiteres Gerät darin. Diese Seite ist nicht verschlüsselt: In einem gemeinsamen Netzwerk könnte jemand deinen Schlüssel austauschen und auch das, was dir angezeigt wird.",
	},
	"key_cancel":    {"Cancel", "Abbrechen"},
	"key_cancelled": {"Cancelled. The key was not taken.", "Abgebrochen. Der Schlüssel wurde nicht übernommen."},
	"key_restart": {
		"You can still start the device normally. The waiting key is discarded then.",
		"Du kannst das Gerät trotzdem normal starten. Der wartende Schlüssel wird dabei verworfen.",
	},
	"key_row":    {"Keys", "Schlüssel"},
	"key_counts": {"your own counts as well", "eigener gilt zusätzlich"},
	"key_accepted": {
		"Your key counts from now on, beside the built-in one. Its fingerprint:",
		"Dein Schlüssel gilt ab jetzt zusätzlich zum eingebauten. Sein Fingerabdruck:",
	},
	"key_not_mine": {"Not yours? Then remove it.", "Nicht deiner? Dann entferne ihn."},
	"err_key_not_yours": {
		"Only the browser that uploaded the key can cancel it.",
		"Abbrechen kann nur der Browser, der den Schlüssel hochgeladen hat.",
	},
	"err_key_pause": {
		"A key was just dropped. So that no other one can slip into its place, the next one can be uploaded in",
		"Gerade wurde ein Schlüssel verworfen. Damit sich kein anderer an seine Stelle schiebt, geht das Hochladen erst wieder in",
	},
	"key_expired": {
		"The button was not pressed in time. The key was not taken.",
		"Die Taste wurde nicht rechtzeitig gedrückt. Der Schlüssel wurde nicht übernommen.",
	},
	"key_removed": {"Your key is removed. Only the built-in one counts now.", "Dein Schlüssel ist entfernt. Jetzt gilt nur noch der eingebaute."},
	"ready_own": {
		"Signed with your own key, not with the built-in one. Its fingerprint:",
		"Signiert mit deinem eigenen Schlüssel, nicht mit dem eingebauten. Sein Fingerabdruck:",
	},
	"err_key": {
		"This is not a public key that can be used: an Ed25519 public key, in base64 or as PEM (PUBLIC KEY). Nothing was changed.",
		"Das ist kein verwendbarer öffentlicher Schlüssel: nötig ist ein öffentlicher Ed25519-Schlüssel, als base64 oder PEM (PUBLIC KEY). Es wurde nichts geändert.",
	},
	"err_key_private": {
		"This is a private key. It does not belong here or anywhere else you upload to. It was not kept. Upload only the public key. The private one went over the network just now, so think about making a new one.",
		"Das ist ein privater Schlüssel. Er gehört weder hierher noch sonst irgendwohin hochgeladen. Er wurde nicht gespeichert. Lade nur den öffentlichen Schlüssel hoch. Der private ging gerade über das Netzwerk, überlege dir also, einen neuen zu erzeugen.",
	},
	"err_key_builtin": {"This is the built-in key. It counts already.", "Das ist der eingebaute Schlüssel. Er gilt bereits."},
	"err_key_waiting": {
		"Another key is waiting for the button. It has to be confirmed or lapse first. If its fingerprint is not yours, do not press the button.",
		"Ein anderer Schlüssel wartet auf den Tastendruck. Er muss erst bestätigt werden oder verfallen. Ist es nicht dein Fingerabdruck, drücke die Taste nicht.",
	},
	"err_key_button": {
		"The device's button cannot be read, so a key cannot be confirmed. Nothing was changed.",
		"Die Taste am Gerät lässt sich nicht lesen, deshalb kann kein Schlüssel bestätigt werden. Es wurde nichts geändert.",
	},
	"err_key_save":   {"The key could not be saved.", "Der Schlüssel konnte nicht gespeichert werden."},
	"err_key_remove": {"The key could not be removed.", "Der Schlüssel konnte nicht entfernt werden."},

	"fetch_system": {"Download the newest system", "Neuestes System laden"},
	"fetch_boot":   {"Download the newest boot image", "Neuestes Boot-Image laden"},
	"fetch_offline": {
		"Downloading needs the internet: connect the device to your Wi-Fi first, or upload the files here.",
		"Zum Laden ist das Internet nötig: Das Gerät zuerst mit deinem WLAN verbinden oder die Dateien hier hochladen.",
	},
	"link": {"Link to a release", "Link zu einer Version"},
	"link_text": {
		"A release's page on GitHub, or the https address of its manifest.json or of one of its files. What is there has to be signed with a key this device trusts.",
		"Die Seite einer Version auf GitHub oder die https-Adresse ihrer manifest.json oder einer ihrer Dateien. Was dort liegt, muss mit einem Schlüssel signiert sein, dem dieses Gerät vertraut.",
	},
	"link_go": {"Load from the link", "Vom Link laden"},
	"offer":   {"What to install?", "Was installieren?"},
	"offer_text": {
		"This release has two files for this device. If the firmware starts and then fails, it is usually the system that needs repair.",
		"Diese Version hat zwei Dateien für dieses Gerät. Startet die Firmware und scheitert dann, muss meistens das System repariert werden.",
	},
	"offer_system": {"Load the system", "System laden"},
	"offer_boot":   {"Load the boot image", "Boot-Image laden"},

	"upload": {"Files of a release", "Dateien einer Version"},
	"upload_text": {
		"Choose three files together: manifest.json, manifest.json.sig, and the system (.tar.gz) or the boot image (.img).",
		"Drei Dateien zusammen auswählen: manifest.json, manifest.json.sig und das System (.tar.gz) oder das Boot-Image (.img).",
	},
	"upload_wait": {
		"Sending a system can take several minutes. This page shows nothing new until all of it has arrived, so please leave it open.",
		"Ein System zu senden kann mehrere Minuten dauern. Diese Seite zeigt erst etwas Neues, wenn alles angekommen ist. Lass sie bitte so lange offen.",
	},
	"upload_manifest": {"the manifest, manifest.json", "das Manifest, manifest.json"},
	"upload_sig":      {"its signature, manifest.json.sig", "die Signatur dazu, manifest.json.sig"},
	"upload_file":     {"the system (.tar.gz) or the boot image (.img)", "das System (.tar.gz) oder das Boot-Image (.img)"},
	"upload_go":       {"Upload and check", "Hochladen und prüfen"},

	"ready":         {"Ready to install", "Bereit zum Installieren"},
	"ready_kind":    {"What", "Was"},
	"ready_version": {"Version", "Version"},
	"ready_size":    {"Size", "Größe"},
	"ready_sum":     {"Checksum", "Prüfsumme"},
	"ready_older": {
		"This version is older than the one on the device. Settings a newer version made may not fit it.",
		"Diese Version ist älter als die auf dem Gerät. Einstellungen einer neueren Version passen möglicherweise nicht dazu.",
	},
	"ready_expired": {
		"This release is past its date: it is an old one, and newer ones have probably fixed problems in it.",
		"Diese Version ist abgelaufen: Sie ist alt, und neuere haben wahrscheinlich Fehler darin behoben.",
	},
	"ready_unsure": {
		"The image does not say itself which device it is for. The signed release has it as the one for this device.",
		"Das Image sagt selbst nicht, für welches Gerät es ist. Die signierte Version führt es als das für dieses Gerät.",
	},
	"ready_system": {
		"It replaces one of the two systems and starts next. The other one stays, and if only one works, it is that one.",
		"Es ersetzt eines der beiden Systeme und startet als nächstes. Das andere bleibt, und wenn nur eines funktioniert, dann dieses.",
	},
	"ready_boot": {
		"The boot image on the device is kept. If the new one does not start, the device goes back to it by itself.",
		"Das bisherige Boot-Image wird aufgehoben. Startet das neue nicht, kehrt das Gerät von selbst dazu zurück.",
	},
	"ready_go":    {"Install", "Installieren"},
	"ready_no":    {"Do not install", "Nicht installieren"},
	"kind_system": {"System", "System"},
	"kind_boot":   {"Boot image", "Boot-Image"},

	"prev":      {"Previous boot image", "Vorheriges Boot-Image"},
	"prev_text": {"Puts back the boot image from before the last change:", "Spielt das Boot-Image von vor der letzten Änderung zurück:"},
	"prev_go":   {"Put it back", "Zurückspielen"},
	"prev_ask": {
		"Really put it back? It replaces the boot image on the device now. Do not unplug the device while it is written.",
		"Wirklich zurückspielen? Es ersetzt das Boot-Image, das jetzt auf dem Gerät ist. Das Gerät dabei nicht ausstecken.",
	},
	"prev_yes":  {"Yes, put it back", "Ja, zurückspielen"},
	"prev_none": {"None is kept on this device.", "Auf diesem Gerät ist keines aufgehoben."},
	"prev_same": {"It is the one in use.", "Es ist das gerade benutzte."},

	"slots":      {"Systems", "Systeme"},
	"slots_text": {"The device holds up to two systems. Choose which one starts next.", "Auf dem Gerät liegen bis zu zwei Systeme. Wähle, welches als nächstes startet."},
	"slots_go":   {"Switch to system", "Wechseln zu System"},

	"wifi": {"Wi-Fi", "WLAN"},
	"wifi_text": {
		"The device leaves the network it is on now. If the new one does not work, it opens its own again.",
		"Das Gerät verlässt dafür sein jetziges Netzwerk. Klappt das neue nicht, öffnet es wieder sein eigenes.",
	},
	"wifi_name":   {"Network", "Netzwerk"},
	"wifi_pick":   {"Choose", "Auswählen"},
	"wifi_open":   {"open", "offen"},
	"wifi_other":  {"Or another network's name", "Oder Name eines anderen Netzwerks"},
	"wifi_key":    {"Wi-Fi password", "WLAN-Passwort"},
	"wifi_go":     {"Connect", "Verbinden"},
	"wifi_failed": {"This network could not be joined:", "Mit diesem Netzwerk hat es nicht geklappt:"},
	"joining": {
		"The device is changing networks. Connect your phone or computer to that network too, wait a minute, and open this address there:",
		"Das Gerät wechselt das Netzwerk. Verbinde auch dein Handy oder deinen Computer damit, warte eine Minute und öffne dort diese Adresse:",
	},
	"joining_router": {
		"If your browser does not find it, look for this name in your router's list of devices and open the address shown there.",
		"Findet dein Browser sie nicht, suche den Namen in der Geräteliste deines Routers und öffne die Adresse, die dort steht.",
	},
	"joining_back": {
		"If the device cannot connect, its own network is back in a few minutes.",
		"Kann sich das Gerät nicht verbinden, ist sein eigenes Netzwerk in ein paar Minuten wieder da.",
	},
	"wifi_jump": {"Go to Wi-Fi", "Zum WLAN"},

	"log": {"Log", "Protokoll"},
	"log_text": {
		"For a problem report. Passwords and the names of your networks are taken out.",
		"Für eine Fehlermeldung. Passwörter und die Namen deiner Netzwerke sind entfernt.",
	},
	"log_go": {"Download the log", "Protokoll herunterladen"},

	"job_upload":  {"Receiving and checking the file.", "Die Datei wird empfangen und geprüft."},
	"job_fetch":   {"Downloading.", "Wird geladen."},
	"job_link":    {"Loading from the link.", "Wird vom Link geladen."},
	"job_install": {"Installing. This takes a few minutes.", "Wird installiert. Das dauert ein paar Minuten."},
	"job_restore": {"Putting the boot image back.", "Das Boot-Image wird zurückgespielt."},
	"job_slot":    {"Changing the system.", "Das System wird gewechselt."},

	"staged":           {"The file is right and can be installed.", "Die Datei ist in Ordnung und kann installiert werden."},
	"offered":          {"The release is signed for this device. Nothing was changed yet.", "Die Version ist gültig signiert. Es wurde noch nichts geändert."},
	"done_system":      {"The system is installed. Start the device normally to use it.", "Das System ist installiert. Starte das Gerät normal, um es zu benutzen."},
	"done_boot":        {"The boot image is installed and on trial. Start the device normally to use it.", "Das Boot-Image ist installiert und auf Probe. Starte das Gerät normal, um es zu benutzen."},
	"done_boot_memory": {"The boot image is installed. There is no earlier one the device could go back to by itself. Start the device normally to use it.", "Das Boot-Image ist installiert. Es gibt kein früheres, zu dem das Gerät von selbst zurückkehren könnte. Starte das Gerät normal, um es zu benutzen."},
	"done_restore":     {"The previous boot image is back.", "Das vorherige Boot-Image ist wieder da."},
	"done_slot":        {"Done. That system starts next.", "Erledigt. Dieses System startet als nächstes."},

	"err_manifest": {"This firmware is not signed with a key this device trusts. Nothing was changed.", "Diese Firmware ist nicht mit einem Schlüssel signiert, dem dieses Gerät vertraut. Es wurde nichts geändert."},
	"err_file":     {"This file does not belong to that release, is damaged, or is for another device. Nothing was changed.", "Diese Datei gehört nicht zu dieser Version, ist beschädigt oder für ein anderes Gerät. Es wurde nichts geändert."},
	"err_board":    {"This boot image is for another device. Nothing was changed.", "Dieses Boot-Image ist für ein anderes Gerät. Es wurde nichts geändert."},
	"err_image":    {"There is no whole boot image where one is needed.", "Dort, wo ein vollständiges Boot-Image nötig ist, liegt keines."},
	"err_room":     {"There is not enough room on the device. Nothing was changed.", "Auf dem Gerät ist nicht genug Platz. Es wurde nichts geändert."},
	"err_store":    {"The device's storage for systems cannot be read.", "Der Speicher für Systeme ist auf dem Gerät nicht lesbar."},
	"err_readback": {"What was written does not read back right. The storage may be worn out.", "Das Geschriebene ließ sich nicht fehlerfrei zurücklesen. Der Speicher könnte verschlissen sein."},
	"err_clock":    {"The device does not know the time yet, and without it no download can be trusted. Try again in a minute, or upload the files.", "Das Gerät kennt die Uhrzeit noch nicht, und ohne sie ist keinem Download zu trauen. Versuche es in einer Minute erneut oder lade die Dateien hoch."},
	"err_expired": {
		"The newest release on offer is past its date, so the device does not load it by itself. You can still install it: load it from its link, or upload its files.",
		"Die neueste angebotene Version ist abgelaufen, deshalb lädt das Gerät sie nicht von selbst. Installieren kannst du sie trotzdem: über ihren Link oder indem du ihre Dateien hochlädst.",
	},
	"err_unsure_date": {
		"By the device's clock the newest release is past its date, but the clock may be wrong: no time server answered. Check the device's network and try again, or upload the files.",
		"Nach der Uhr des Geräts ist die neueste Version abgelaufen, aber die Uhr geht vielleicht falsch: Kein Zeitserver hat geantwortet. Prüfe das Netzwerk des Geräts und versuche es erneut oder lade die Dateien hoch.",
	},
	"err_reach": {
		"The server with the releases cannot be reached. Check the device's network and try again.",
		"Der Server mit den Versionen ist nicht erreichbar. Prüfe das Netzwerk des Geräts und versuche es erneut.",
	},
	"err_gone":    {"There is nothing waiting to be installed any more.", "Es wartet nichts mehr auf die Installation."},
	"err_wifi":    {"A network needs a name, and its password has at least 8 characters.", "Ein Netzwerk braucht einen Namen, und sein Passwort hat mindestens 8 Zeichen."},
	"err_upload":  {"The upload did not arrive whole. Please choose all three files again.", "Der Upload ist nicht vollständig angekommen. Bitte alle drei Dateien erneut auswählen."},
	"err_missing": {"The upload is not complete. Choose all three files together. This was missing:", "Der Upload ist nicht vollständig. Bitte alle drei Dateien zusammen auswählen. Das hat gefehlt:"},
	"err_twice":   {"Two of the files are of the same kind. Choose one manifest, its signature, and one system or boot image.", "Zwei der Dateien sind von derselben Art. Bitte ein Manifest, seine Signatur und ein System oder Boot-Image auswählen."},
	"err_fetch":   {"The download did not work.", "Das Laden hat nicht geklappt."},
	"err_link":    {"Loading from the link did not work.", "Das Laden vom Link hat nicht geklappt."},
	"err_link_bad": {
		"This link cannot be used. It has to start with https:// and have no user name or password in it.",
		"Dieser Link ist nicht verwendbar. Er muss mit https:// beginnen und darf keine Anmeldedaten enthalten.",
	},
	"err_link_reach": {
		"The server at this link cannot be reached. Check the link and the device's network, and try again.",
		"Der Server hinter dem Link ist nicht erreichbar. Prüfe den Link und das Netzwerk des Geräts und versuche es erneut.",
	},
	"err_link_none": {
		"There is no release at this link: its manifest.json or manifest.json.sig is missing there.",
		"Hinter diesem Link liegt keine Version: manifest.json oder manifest.json.sig fehlt dort.",
	},
	"err_link_redirect": {
		"The link leads on to an address without https, or too many times in a row. Nothing was loaded from there.",
		"Der Link leitet auf eine Adresse ohne https weiter oder zu oft hintereinander. Von dort wurde nichts geladen.",
	},
	"err_link_address": {
		"The link leads to the device itself or to its own network. Nothing was loaded from there.",
		"Der Link führt zum Gerät selbst oder in sein eigenes Netz. Von dort wurde nichts geladen.",
	},
	"err_link_cert": {
		"The server's certificate is not trusted, so nothing was loaded from it.",
		"Dem Zertifikat des Servers ist nicht zu trauen, deshalb wurde nichts von ihm geladen.",
	},
	"err_link_time": {
		"The server's certificate is not valid at the device's time. The device's clock may be wrong: try again in a minute, or upload the files.",
		"Das Zertifikat des Servers gilt zur Uhrzeit des Geräts nicht. Vielleicht geht die Uhr des Geräts falsch: Versuche es in einer Minute erneut oder lade die Dateien hoch.",
	},
	"err_none_here": {"This release has no file for this device.", "Diese Version hat keine Datei für dieses Gerät."},
	"err_install":   {"Installing did not work.", "Das Installieren hat nicht geklappt."},
	"err_restore":   {"Putting the boot image back did not work.", "Das Zurückspielen hat nicht geklappt."},
	"err_slot":      {"Changing the system did not work.", "Der Wechsel hat nicht geklappt."},
	"err_restart":   {"The restart did not work.", "Der Neustart hat nicht geklappt."},
}
