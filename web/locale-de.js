/** German catalog. Technical units, protocol names, and product names stay invariant. */

const common = {
  "common.skipToMain": "Zum Hauptinhalt springen",
  "preferences.title": "Einstellungen",
  "preferences.language": "Sprache",
  "preferences.appearance": "Darstellung",
  "language.system": "System · {locale}",
  "theme.system": "System",
  "theme.light": "Hell",
  "theme.dark": "Dunkel",

  "preferences.close": "Einstellungen schließen",
  "theme.resolved": "System · {mode}",
  "history.remember": "Letzte Tests speichern",
  "history.rememberHint": "Bis zu {limit} im Browser.",
  "history.saved": "{count} von {limit} im Browser.",
  "history.stop": "Speichern beenden?",
  "history.clearOne": "Das löscht 1 Test aus diesem Browser.",
  "history.clearMany": "Das löscht {count} Tests aus diesem Browser.",
  "history.keepResult": "Das Ergebnis bleibt sichtbar.",
  "history.keepTests": "Tests behalten",
  "history.deleteOne": "1 Test löschen",
  "history.deleteMany": "{count} Tests löschen",
  "history.changed": "Die gespeicherten Tests haben sich geändert. Prüfen Sie sie vor dem Ausschalten erneut.",
  "history.unavailable": "Der Verlauf konnte in diesem Browser nicht aktualisiert werden.",

  "nav.speedTest": "Speedtest",
  "nav.privacy": "Datenschutz",
  "nav.impressum": "Impressum",
};

const measurements = {
  "result.download": "Download",
  "result.upload": "Upload",
  "result.loadedLatencyAdvisory": "Unter Last können Anrufe und Spiele ins Stocken geraten.",
  "metric.latency": "Latenz",
  "metric.latencyChange": "Änderung",
  "metric.latencyChangeDescription":
    "Latenz unter Last abzüglich der Latenz im Leerlauf. Ein positiver Wert bedeutet, dass die Verbindung unter Last langsamer reagiert.",
  "metric.idleLatency": "Leerlauf",
  "metric.jitter": "Jitter",
  "metric.loadedLatency": "Unter Last",
  "metric.bufferbloat": "Bufferbloat",
  "metric.helpSummary": "Was bedeuten die Werte?",
  "metric.idleLatencyDescription":
    "Zeit zum Server und zurück, wenn die Verbindung frei ist. Niedriger ist besser.",
  "metric.jitterDescription":
    "Schwankung zwischen Latenzmessungen. Hoher Jitter stört Anrufe und Spiele.",
  "metric.loadedLatencyDescription":
    "Zeit zum Server und zurück, während die Verbindung ausgelastet ist. Je niedriger, desto reaktionsschneller bleibt sie.",
  "metric.bufferbloatDescription":
    "Anstieg der Latenz unter Last, bewertet von A+ bis F. Niedrige Noten bedeuten mehr Verzögerung.",
  "network.publicIpAtTest": "Öffentliche IP-Adressen beim Test",
};

const speedTest = {
  "common.error": "Fehler",
  "common.success": "Erfolgreich",
  "test.speedTitle": "Speedtest",

  "server.connecting": "Verbindung wird hergestellt…",
  "server.ready": "Bereit",
  "server.offline": "Offline",
  "test.heading": "Internet-Speedtest mit openByte",
  "test.startAria": "GO — Speedtest starten",
  "test.startShort": "GO",
  "test.offlineHint": "Erneuter Versuch erfolgt automatisch.",
  "network.publicIp": "Öffentliche IP-Adressen",
  "network.detecting": "Wird ermittelt…",
  "network.notDetected": "Nicht verfügbar",
  "test.progressAria": "Netzwerkmessung läuft",
  "test.idleLatency": "Latenz im Leerlauf",
  "test.live.ping": "Ping läuft",
  "test.live.download": "Download läuft",
  "test.live.upload": "Upload läuft",
  "test.phase.ping": "Ping",
  "test.phase.download": "Download",
  "test.phase.upload": "Upload",
  "test.phaseInProgress": "Gesamtfortschritt des Tests · {phase}",
  "test.cancel": "Abbrechen",

  "result.heading": "Test abgeschlossen",
  "result.traceRange": "{direction}-Verlauf. Die Geschwindigkeit lag zwischen {low} und {high}.",
  "network.hide": "Ausblenden",
  "network.show": "Anzeigen",
  "network.hideIPs": "IP-Adressen ausblenden",
  "network.showIPs": "IP-Adressen anzeigen",
  "network.hidden": "Ausgeblendet",
  "history.current": "Dieser Test",
  "history.latest": "Neuester Test",
  "history.compare": "Mit Test vom {time} vergleichen",
  "history.pick": "Wählen Sie einen früheren Test zum Vergleich mit dem neuesten.",
  "history.pickCurrent": "Wählen Sie einen Test zum Vergleich mit diesem Ergebnis.",
  "history.remove": "Test vom {time} löschen",
  "history.deleteTitle": "Gespeicherten Test löschen?",
  "history.confirm": "Test vom {time} aus diesem Browser löschen?",
  "history.keepTest": "Test behalten",
  "history.deleteItem": "Test löschen",
  "history.unchanged": "Keine sichtbare Änderung",
  "history.deleteFailed": "Test konnte nicht gelöscht werden.",
  "share.imageFailed": "Bild konnte nicht geteilt werden. Versuchen Sie „PNG sichern“.",
  "share.image": "Bild teilen",
  "language.pending": "Die Sprache wechselt nach dem Test.",
  "language.keep": "Die Sprache wechselt, wenn Sie dieses Ergebnis verlassen.",
  "history.last": "Letzter Test",
  "history.all": "Alle Tests",
  "history.heading": "Letzte Tests",

  "action.testAgain": "Nochmal testen",
  "action.share": "Teilen",
  "action.copyLink": "Link kopieren",
  "history.comparedLabel": "Vergleich mit",
  "history.older": "Älterer Test",
  "history.newer": "Neuerer Test",
  "action.close": "Schließen",
  "share.link": "Link teilen",
  "share.result": "Ergebnis teilen",
  "share.download": "PNG sichern",
  "share.failed": "Bild konnte nicht erstellt werden.",
  "history.compared": "Vergleich mit dem Test vom {time}",
  "history.was": "zuvor {grade}",
  "share.color": "Kartenfarbe",
  "share.ocean": "Ozean",
  "share.sunset": "Abendrot",
  "share.night": "Nacht",
  "share.includeIPs": "IP-Adressen teilen",
  "share.notice": "Der Link und das Bild zeigen Ihre öffentlichen IP-Adressen.",
  "share.preparing": "Link wird erstellt…",
  "share.copied": "Link kopiert",
  "share.unavailable": "Link konnte nicht erstellt werden. Bitte erneut versuchen.",
  "share.nativeTitle": "openByte-Speedtest-Ergebnis",
  "share.copyPrompt": "Diesen Link kopieren:",

  "announcement.complete":
    "Speedtest abgeschlossen. Download {download}. Upload {upload}. Latenz {latency}.",
  "announcement.completeWithGrade":
    "Speedtest abgeschlossen. Download {download}. Upload {upload}. Latenz {latency}. Bufferbloat-Bewertung {grade}.",
  "error.testInProgress": "Ein Test läuft bereits.",
  "error.serverNotReady":
    "Server nicht erreichbar. Bitte bei bestehender Verbindung erneut versuchen.",
  "error.testFailed": "Speedtest fehlgeschlagen. Bitte erneut versuchen.",
  "worker.unsupported": "Dieser Browser kann den Speedtest nicht ausführen.",
  "worker.failed": "Der Speedtest wurde gestoppt. Bitte erneut versuchen.",
  "worker.unreadable": "Der Speedtest hat ungültige Daten geliefert.",
  "download.network":
    "Netzwerkfehler während des Downloads. Bitte erneut versuchen.",
  "upload.network":
    "Netzwerkfehler während des Uploads. Bitte erneut versuchen.",
  "server.overloaded":
    "Der Server ist überlastet. Bitte in Kürze erneut versuchen.",
  "download.noStreams": "Download-Test fehlgeschlagen. Bitte erneut versuchen.",
  "upload.noStreams": "Upload-Test fehlgeschlagen. Bitte erneut versuchen.",
};

const sharedResult = {
  "meta.shared.title": "openByte — Geteiltes Testergebnis",
  "result.sharedHeading": "Testergebnis",
  "result.server": "Server",
  "result.shared": "Geteilt am",
  "result.loading": "Ergebnis wird geladen…",
  "action.runOwnTest": "Eigenen Speedtest starten",
  "action.runSpeedTest": "Speedtest starten",

  "error.resultNotFound":
    "Ergebnis nicht gefunden oder nicht mehr verfügbar.",
  "error.resultServer": "Serverfehler beim Laden des Ergebnisses.",
  "error.resultUnavailable": "Ergebnis kann nicht geladen werden.",
  "error.resultInvalidPayload": "Ungültige Ergebnisdaten.",
  "error.resultRender": "Ergebnis kann nicht angezeigt werden.",
  "error.resultInvalidId": "Dieser Ergebnislink ist ungültig.",
  "error.resultTimeout":
    "Das Laden des Ergebnisses dauert zu lange. Bitte erneut versuchen.",
};

const privacy = {
  "privacy.meta.title": "openByte — Datenschutz",
  "privacy.heading": "Datenschutz und Datenverarbeitung",
  "privacy.intro":
    "Ihr Browser berechnet das Testergebnis. Erst wenn Sie „Link teilen“ oder „Link kopieren“ wählen, speichert der Server das Ergebnis. Standardmäßig enthält der Link keine IP-Adressen.",
  "privacy.updated": "Stand 23. Dezember 2026",
  "privacy.scope.heading": "Beim Öffnen der Testseite",
  "privacy.scope.body":
    "Der Server sieht die IP-Adresse jeder Verbindung. Schon vor dem Test sendet Ihr Browser kurze Anfragen, um die Erreichbarkeit zu prüfen und Ihre öffentlichen IPv4- und IPv6-Adressen anzuzeigen, soweit verfügbar. Anhand der IP-Adresse begrenzt der Server auch gleichzeitige Übertragungen und Anfragen zum Speichern oder Abrufen von Ergebnissen.",
  "privacy.test.heading": "Während des Speedtests",
  "privacy.test.body":
    "Ihr Browser und der Server tauschen zufällig erzeugte Daten aus, um die Download- und Uploadgeschwindigkeit zu messen. Für den Upload erzeugt Ihr Browser die Testdaten selbst. Der Server zählt die empfangenen Bytes und verwirft die Daten. Anhand kurzer Anfragen misst Ihr Browser die Antwortzeit (Latenz), ihre Schwankungen (Jitter) und die Latenz unter Last.",
  "privacy.share.heading": "Ergebnis teilen",
  "privacy.share.body":
    "„Teilen“ öffnet eine lokale Vorschau. Wenn Sie „Link teilen“ oder „Link kopieren“ wählen, speichert der Server eine Kopie und erstellt einen Link. Alle mit diesem Link sehen die Download- und Uploadgeschwindigkeit, Latenz, Jitter, Latenz unter Last, die Bufferbloat-Note, den Servernamen und den Zeitpunkt des Teilens. Beim Schließen der Vorschau wird die Freigabe der IP-Adressen zurückgesetzt. Die Kopie bleibt gespeichert. PNG-Bilder erstellt Ihr Browser lokal, ohne das Ergebnis auf dem Server zu speichern. Mit „IP-Adressen teilen“ zeigen Sie Ihre öffentlichen IP-Adressen im Link und im Bild an. Für die beiden Varianten gibt es getrennte Links. Bestehende Links bleiben unverändert.",
  "privacy.retention.heading": "Wie lange Links gültig bleiben",
  "privacy.retention.body":
    "Der Server prüft die gespeicherten Ergebnisse beim Start und danach stündlich. Er löscht Ergebnisse, die älter als die eingestellte Aufbewahrungsdauer sind (standardmäßig 90 Tage). Bleiben zu viele Ergebnisse übrig, löscht er die ältesten zuerst. Sobald ein Ergebnis gelöscht ist, funktioniert der Link nicht mehr.",
  "privacy.local.heading": "Was im Browser bleibt",
  "privacy.local.body":
    "Ihr Browser speichert Ihre Auswahl für Sprache und Darstellung. Der lokale Verlauf ist standardmäßig ausgeschaltet. Wenn Sie ihn einschalten, speichert dieser Browser bis zu 10 Tests mit Zeitpunkt, Geschwindigkeiten, Latenz im Leerlauf und unter Last, Jitter und Bufferbloat-Note für lokale Vergleiche. Sie können einzelne Tests löschen. Beim Ausschalten des Verlaufs werden Sie gebeten, das Löschen gespeicherter Tests zu bestätigen. Wenn Sie die Websitedaten löschen, werden ebenfalls alle lokalen Einträge gelöscht. Geteilte Ergebnisse auf dem Server bleiben davon unberührt.",
  "privacy.local.tab":
    "Das Augensymbol blendet die Adressen auf der Startseite für diesen Tab aus. Die Adressabfragen laufen weiter. Bei einem Sprachwechsel speichert der Tab die Messwerte und IP-Adressen des abgeschlossenen Tests kurz im Sitzungsspeicher, auch bei ausgeschaltetem Verlauf. Beim Neuladen entfernt die Seite diese Kopie.",
  "privacy.logs.heading": "Anfrageprotokolle und Limits",
  "privacy.logs.body":
    "Um Fehler und langsame Anfragen zu untersuchen, kann openByte bei API-Anfragen die IP-Adresse, die Anfragemethode, den Pfad, den Antwortstatus und die Dauer protokollieren. Der Pfad kann die Kennung eines geteilten Ergebnisses enthalten. Ping-Anfragen erscheinen nicht im Zugriffsprotokoll. Die Anfragezähler pro IP-Adresse liegen im Arbeitsspeicher. Nach 10 Minuten ohne Aktivität können sie gelöscht werden. Ein Neustart löscht alle Zähler.",
  "privacy.tracking.heading": "Cookies und Tracking",
  "privacy.tracking.body":
    "openByte stellt Schriften und andere Seiteninhalte selbst bereit. Es verwendet weder Cookies noch Werbetracker oder externe Analysedienste.",
};

export const de = Object.freeze({
  ...common,
  ...(import.meta.catalog === "privacy" ? {} : measurements),
  ...(!import.meta.catalog || import.meta.catalog === "speedtest" ? speedTest : {}),
  ...(!import.meta.catalog || import.meta.catalog === "results" ? sharedResult : {}),
  ...(!import.meta.catalog || import.meta.catalog === "privacy" ? privacy : {}),
});
