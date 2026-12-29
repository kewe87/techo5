package locale

// The words for telling one browser asking to be let into the setup page from another
// (feature/setup), added to the tables from here so that they are left as they are.
func init() {
	for key, texts := range map[string]map[string]string{
		"web_code_on_screen": {
			"":            "Compare the code first. If the device shows the same one, tap Allow there, otherwise Not now.",
			"ca":          "El dispositiu mostra el mateix codi. Permet-ho allà només si coincideixen.",
			"ca-valencia": "El dispositiu mostra el mateix codi. Permet-ho allí només si coincidixen.",
			"es":          "El dispositivo muestra el mismo código. Permítelo allí solo si coinciden.",
			"fr":          "L'appareil affiche le même code. N'autorisez sur l'appareil que si les deux sont identiques.",
			"gl":          "O dispositivo amosa o mesmo código. Permíteo alí só se coinciden.",
			"it":          "Il dispositivo mostra lo stesso codice. Consenti lì solo se i due coincidono.",
			"nl":          "Het apparaat toont dezelfde code. Sta het daar alleen toe als ze gelijk zijn.",
			"ja":          "デバイスにも同じコードが表示されます。二つが一致する場合のみ、デバイスで許可してください。",
			"de":          "Vergleiche zuerst den Code. Steht auf dem Gerät derselbe, tippe dort auf Erlauben, sonst auf Nicht jetzt.",
			"ro":          "Dispozitivul arată același cod. Permite acolo doar dacă cele două se potrivesc.",
			"tr":          "Cihaz aynı kodu gösterir. Orada yalnızca ikisi aynıysa izin verin.",
			"pl":          "Urządzenie pokazuje ten sam kod. Zezwól na nim tylko wtedy, gdy oba są takie same.",
		},
		"web_code_in_ha": {
			"":            "This is this browser's code. Setup page asking in Home Assistant shows the code of the browser that is asking.",
			"ca":          "Aquest és el codi d'aquest navegador. A Home Assistant, «Setup page asking» mostra el codi del navegador que demana accés.",
			"ca-valencia": "Este és el codi d'este navegador. En Home Assistant, «Setup page asking» mostra el codi del navegador que demana entrar.",
			"es":          "Este es el código de este navegador. En Home Assistant, «Setup page asking» muestra el código del navegador que pide acceso.",
			"fr":          "Ceci est le code de ce navigateur. Dans Home Assistant, « Setup page asking » affiche le code du navigateur qui demande l'accès.",
			"gl":          "Este é o código deste navegador. En Home Assistant, «Setup page asking» amosa o código do navegador que pide acceso.",
			"it":          "Questo è il codice di questo browser. In Home Assistant, «Setup page asking» mostra il codice del browser che chiede l'accesso.",
			"nl":          "Dit is de code van deze browser. In Home Assistant toont ‘Setup page asking’ de code van de browser die om toegang vraagt.",
			"ja":          "これはこのブラウザーのコードです。Home Assistantの「Setup page asking」には、許可を求めているブラウザーのコードが表示されます。",
			"de":          "Das ist der Code dieses Browsers. In Home Assistant zeigt „Setup page asking“ den Code des Browsers, der gerade um Zugang bittet.",
			"ro":          "Acesta este codul acestui browser. În Home Assistant, „Setup page asking” arată codul browserului care cere acces.",
			"tr":          "Bu, bu tarayıcının kodu. Home Assistant'taki “Setup page asking”, erişim isteyen tarayıcının kodunu gösterir.",
			"pl":          "To kod tej przeglądarki. W Home Assistant „Setup page asking” pokazuje kod przeglądarki, która prosi o dostęp.",
		},
		"web_code_not_this_browser": {
			"":            "The code the device shows belongs to that browser, not to this one: do not allow it unless that browser is yours.",
			"ca":          "El codi que mostra el dispositiu és d'aquell navegador, no d'aquest: no ho permetis si aquell navegador no és teu.",
			"ca-valencia": "El codi que mostra el dispositiu és d'aquell navegador, no d'este: no ho permetes si aquell navegador no és teu.",
			"es":          "El código que muestra el dispositivo es de ese otro navegador, no de este: no lo permitas si ese navegador no es tuyo.",
			"fr":          "Le code affiché par l'appareil est celui de cet autre navigateur, pas de celui-ci : n'autorisez pas si ce navigateur n'est pas le vôtre.",
			"gl":          "O código que amosa o dispositivo é daquel navegador, non deste: non o permitas se aquel navegador non é teu.",
			"it":          "Il codice mostrato dal dispositivo è di quel browser, non di questo: non consentirlo se quel browser non è tuo.",
			"nl":          "De code op het apparaat hoort bij die browser, niet bij deze: sta het niet toe als die browser niet van jou is.",
			"ja":          "デバイスに表示されているコードはそのブラウザーのもので、このブラウザーのものではありません。そのブラウザーがあなたのものでなければ許可しないでください。",
			"de":          "Der Code auf dem Gerät gehört zu jenem Browser, nicht zu diesem: Erlaube es nicht, wenn jener Browser nicht dir gehört.",
			"ro":          "Codul arătat de dispozitiv este al acelui browser, nu al acestuia: nu permite dacă acel browser nu e al tău.",
			"tr":          "Cihazdaki kod o tarayıcıya ait, bu tarayıcıya değil: o tarayıcı sizin değilse izin vermeyin.",
			"pl":          "Kod na urządzeniu należy do tamtej przeglądarki, nie do tej: nie zezwalaj, jeśli tamta przeglądarka nie jest Twoja.",
		},
		"web_another_browser_asking_no_screen": {
			"":            "Another browser is asking to be let in just now. If that is not one of yours, do not press anything at the device. Asking from this browser sends both away, so that nobody is let in by mistake.",
			"ca":          "Ara mateix un altre navegador demana accés. Si no és un dels teus, no premis res al dispositiu. Si ho demanes des d'aquest navegador, es rebutgen tots dos, perquè no entri ningú per error.",
			"ca-valencia": "Ara mateix un altre navegador demana entrar. Si no és un dels teus, no premes res en el dispositiu. Si ho demanes des d'este navegador, es rebutgen els dos, perquè no entre ningú per error.",
			"es":          "Otro navegador está pidiendo acceso en este momento. Si no es uno de los tuyos, no pulses nada en el dispositivo. Si lo pides desde este navegador, se rechazan los dos, para que nadie entre por error.",
			"fr":          "Un autre navigateur demande l'accès en ce moment. Si ce n'est pas l'un des vôtres, n'appuyez sur rien sur l'appareil. Faire la demande depuis ce navigateur les écarte tous les deux, pour que personne n'entre par erreur.",
			"gl":          "Outro navegador está a pedir acceso agora mesmo. Se non é un dos teus, non premas nada no dispositivo. Se o pides desde este navegador, rexéitanse os dous, para que ninguén entre por erro.",
			"it":          "Un altro browser sta chiedendo l'accesso proprio ora. Se non è uno dei tuoi, non premere nulla sul dispositivo. Chiedendo da questo browser vengono respinti entrambi, così nessuno entra per sbaglio.",
			"nl":          "Er vraagt net een andere browser om toegang. Is die niet van jou, druk dan nergens op bij het apparaat. Als je het vanuit deze browser vraagt, worden beide weggestuurd, zodat niemand per ongeluk binnenkomt.",
			"ja":          "別のブラウザーが今、許可を求めています。それがあなたのものでなければ、デバイスのボタンは何も押さないでください。このブラウザーから求めると両方とも取り消されるため、誤って許可することがありません。",
			"de":          "Gerade bittet ein anderer Browser um Zugang. Ist das keiner von deinen, drücke am Gerät nichts. Bittest du von diesem Browser aus, werden beide abgewiesen, damit niemand versehentlich eingelassen wird.",
			"ro":          "Un alt browser cere acces chiar acum. Dacă nu e unul dintre ale tale, nu apăsa nimic pe dispozitiv. Dacă ceri din acest browser, sunt respinse amândouă, ca nimeni să nu intre din greșeală.",
			"tr":          "Şu anda başka bir tarayıcı erişim istiyor. Sizin değilse cihazda hiçbir şeye basmayın. Bu tarayıcıdan isterseniz ikisi de geri çevrilir; böylece kimse yanlışlıkla içeri alınmaz.",
			"pl":          "Właśnie o dostęp prosi inna przeglądarka. Jeśli nie jest Twoja, niczego nie naciskaj na urządzeniu. Prośba z tej przeglądarki odsyła obie, aby nikogo nie wpuścić przez pomyłkę.",
		},
		"web_page_several_browsers": {
			"":            "Two browsers asked",
			"ca":          "Dos navegadors han demanat accés",
			"ca-valencia": "Dos navegadors han demanat entrar",
			"es":          "Dos navegadores han pedido acceso",
			"fr":          "Deux navigateurs ont demandé l'accès",
			"gl":          "Dous navegadores pediron acceso",
			"it":          "Due browser hanno chiesto l'accesso",
			"nl":          "Twee browsers vroegen om toegang",
			"ja":          "二つのブラウザーが許可を求めました",
			"de":          "Zwei Browser haben angefragt",
			"ro":          "Două browsere au cerut acces",
			"tr":          "İki tarayıcı erişim istedi",
			"pl":          "Dwie przeglądarki poprosiły o dostęp",
		},
		"web_said_several": {
			"":            "Two browsers asked to be let in at about the same time, and this device cannot show which one it would let in, so it sent both away. Wait half a minute, then ask again. If this keeps happening, somebody else on your network is asking.",
			"ca":          "Dos navegadors han demanat accés gairebé alhora, i aquest dispositiu no pot mostrar quin deixaria entrar, així que els ha rebutjat tots dos. Espera mig minut i torna-ho a demanar. Si es repeteix, algú altre de la teva xarxa ho està demanant.",
			"ca-valencia": "Dos navegadors han demanat entrar quasi alhora, i este dispositiu no pot mostrar quin deixaria entrar, així que els ha rebutjat els dos. Espera mig minut i torna-ho a demanar. Si es repetix, algú altre de la teua xarxa ho està demanant.",
			"es":          "Dos navegadores han pedido acceso casi a la vez, y este dispositivo no puede mostrar a cuál dejaría entrar, así que ha rechazado los dos. Espera medio minuto y vuelve a pedirlo. Si se repite, alguien más en tu red lo está pidiendo.",
			"fr":          "Deux navigateurs ont demandé l'accès à peu près en même temps, et cet appareil ne peut pas montrer lequel il laisserait entrer : il les a donc écartés tous les deux. Attendez une demi-minute, puis redemandez. Si cela se répète, quelqu'un d'autre sur votre réseau demande l'accès.",
			"gl":          "Dous navegadores pediron acceso case á vez, e este dispositivo non pode amosar a cal deixaría entrar, así que rexeitou os dous. Agarda medio minuto e pídeo de novo. Se se repite, alguén máis na túa rede o está a pedir.",
			"it":          "Due browser hanno chiesto l'accesso quasi insieme, e questo dispositivo non può mostrare quale farebbe entrare, quindi li ha respinti entrambi. Aspetta mezzo minuto e chiedi di nuovo. Se continua a succedere, qualcun altro sulla tua rete sta chiedendo.",
			"nl":          "Twee browsers vroegen bijna tegelijk om toegang, en dit apparaat kan niet laten zien welke het zou toelaten, dus het heeft beide weggestuurd. Wacht een halve minuut en vraag het opnieuw. Blijft dit gebeuren, dan vraagt iemand anders op je netwerk het.",
			"ja":          "二つのブラウザーがほぼ同時に許可を求めました。このデバイスはどちらを許可するのかを表示できないため、両方とも取り消しました。30秒待ってから、もう一度求めてください。何度も起こる場合は、ネットワーク上の別の誰かが求めています。",
			"de":          "Zwei Browser haben fast gleichzeitig um Zugang gebeten, und dieses Gerät kann nicht zeigen, welchen es einlassen würde. Darum hat es beide abgewiesen. Warte eine halbe Minute und frag dann erneut. Passiert das immer wieder, fragt jemand anderes in deinem Netz an.",
			"ro":          "Două browsere au cerut acces aproape în același timp, iar acest dispozitiv nu poate arăta pe care l-ar lăsa să intre, așa că le-a respins pe amândouă. Așteaptă o jumătate de minut, apoi cere din nou. Dacă se tot întâmplă, altcineva din rețeaua ta cere acces.",
			"tr":          "İki tarayıcı neredeyse aynı anda erişim istedi; bu cihaz hangisine erişim vereceğini gösteremediği için ikisini de geri çevirdi. Yarım dakika bekleyip yeniden isteyin. Bu sürekli oluyorsa ağınızda başka biri istiyor demektir.",
			"pl":          "Dwie przeglądarki poprosiły o dostęp niemal jednocześnie, a to urządzenie nie może pokazać, którą by wpuściło, więc odesłało obie. Odczekaj pół minuty i poproś ponownie. Jeśli to się powtarza, o dostęp prosi ktoś inny w Twojej sieci.",
		},
	} {
		for lang, text := range texts {
			if lang == "" {
				uiEnglish[key] = text
				continue
			}
			uiTranslations[lang][key] = text
		}
	}
}
