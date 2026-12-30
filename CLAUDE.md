# Partyspiel
Partyspiel fürs WLAN: Laptop am Fernseher zeigt `/tv`, Gäste spielen im Handy-Browser auf `/`.

- `main.go`: Server und komplette Spiellogik (Phasen: lobby, intro, play, race, reveal, board, final). Nur Go-Standardbibliothek.
- `web/tv.html`, `web/handy.html`: Ansichten, reines HTML/JS, fragen den Server regelmäßig ab. `web/qrcode.js`: qrcode-generator (MIT).
- `fragen.json`: alle Fragen und Melodien. `musik/`: eigene Songs.
- Liegen `web/` und `fragen.json` neben der EXE, werden sie von dort gelesen; Änderungen daran brauchen keinen Neubau (`fragen.json` wird bei jedem Spielstart gelesen, `web/` beim Neuladen der Seite).
- Neu bauen nur nach Änderungen an `main.go` (braucht Go): `go build -o Partyspiel.exe .`
- Alles muss ohne Internet laufen, also keine externen Skripte oder Schriften. Texte auf Deutsch.
- Geplant: Durak und Poker (eigene Karten auf dem Handy, Tisch auf dem Fernseher).

## Cloud
- Ist `PORT` gesetzt, läuft der Server im Cloud-Betrieb (Render: Build `go build -o app .`, Start `./app`). `TV_PIN` als Umgebungsvariable setzen, nie ins Repository schreiben. Die Adresse kommt aus `RENDER_EXTERNAL_URL`.
- `/tv` fragt dort nach der PIN; mit derselben PIN wird man am Handy Spielleitung.
- Spielstand liegt nur im Arbeitsspeicher, ein Neustart löscht ihn.
- `web/tv.html` ist für ältere Fernseher-Browser gehalten (Chrome 58): kein `?.`, `??`, `inset`.
- DJ-Runden: Phase `dj`, Songs aus `fragen.json` unter `songs`. Der Titel geht nur an die Spielleitung.
