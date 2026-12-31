package main

// Mörder des Abends: läuft neben allen anderen Spielen her.
// Rollen und Wörter gehen nur über /api/me ans eigene Handy, nie in die TV-Daten.

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	mrand "math/rand"
	"net/http"
	"sort"
	"strings"
	"time"
)

type Mensch struct {
	Name, Emoji string
	Moerder     bool
	Wort        string
	Spur        []string  // nur Mörder: drei Wörter, eins davon ist das eigene
	Tot         bool      // ermordet, abgewählt oder gegangen
	Bekannt     bool      // der Fernseher hat es gemeldet
	Wie         string    // mord, wahl, weg
	Meldung     time.Time // wann der Fernseher den Mord meldet
	Tat         int       // wem gerade „Du bist tot“ gezeigt wird
	TatAb       time.Time
	Frueh       time.Time // vorher kein Mord möglich
	RatWeg      bool      // hat schon eine Versammlung einberufen
}

type Mord struct {
	Leute   map[int]*Mensch
	Ruhe    int // Minuten zwischen zwei Morden
	Anzahl  int
	B       string // Bühne am Fernseher: start tot rat wahl urteil ende, leer = läuft im Hintergrund
	Bis     time.Time
	Halt    bool // das laufende Spiel wurde dafür angehalten
	Danach  bool // nach der Todesmeldung folgt die Versammlung
	Wunsch  string
	RatVon  string
	RatNach time.Time // nächste Versammlung frühestens
	Wahl    map[int]int
	Neu     []int // gerade gemeldete Tote
	Urteil  int
	Stimmen map[int]int
	Sieger  string // harmlos, moerder, abbruch
	Nr      int    // zählt Bühnenwechsel
	V       int    // zählt jede Änderung, für die Sicherung
	Beginn  time.Time
}

var mordWoerter = strings.Fields(`Ananas Traktor Schlumpf Gurkensalat Toaster Dinosaurier Regenschirm Bratwurst Einhorn Kaktus Gummistiefel Waschbär Schwiegermutter Discokugel Rasenmäher Pinguin Spargel Zahnbürste Känguru Bademantel Klobürste Tupperdose Wackelpudding Trampolin Staubsauger Kartoffelsack Lederhose Blockflöte Hausmeister Gartenzwerg Pfannkuchen Zirkus Kreisverkehr Sauerkraut Luftmatratze Alpaka Marmelade Schnorchel Eichhörnchen Bügeleisen Raumschiff Kegelbahn Schubkarre Zwiebelkuchen Badewanne Dackel Currywurst Föhn Papagei Wollsocken Steuererklärung Hüpfburg Ritterburg Ziegenkäse Schneckenhaus Bohrmaschine Gewürzgurke Seepferdchen Briefkasten Karaoke Faultier Rollator Kuckucksuhr Pudelmütze Hafenrundfahrt Teebeutel Bowlingkugel Campingplatz Sonnenbrand Lakritz Fahrstuhl Maulwurf Suppenkelle Radieschen Wäscheleine Flamingo Mikrowelle Ameisenhaufen Kuhglocke Zahnseide Strandkorb`)

func (m *Mord) lebende() (moerder, harmlos int) {
	for _, x := range m.Leute {
		if x.Tot {
			continue
		}
		if x.Moerder {
			moerder++
		} else {
			harmlos++
		}
	}
	return
}

func (m *Mord) ids() []int {
	l := []int{}
	for id := range m.Leute {
		l = append(l, id)
	}
	sort.Ints(l)
	return l
}

func (m *Mord) freiesWort() string {
	weg := map[string]bool{}
	for _, x := range m.Leute {
		weg[x.Wort] = true
	}
	for _, i := range mrand.Perm(len(mordWoerter)) {
		if !weg[mordWoerter[i]] {
			return mordWoerter[i]
		}
	}
	return "Konfetti"
}

func (g *Game) mordStart(ids []int, anzahl, ruhe int) string {
	if g.mord != nil {
		return "Das Mörderspiel läuft schon."
	}
	m := &Mord{Leute: map[int]*Mensch{}, Ruhe: 15, Beginn: time.Now(), Stimmen: map[int]int{}, Wahl: map[int]int{}}
	if ruhe > 0 {
		m.Ruhe = min(120, ruhe)
	}
	for _, p := range g.players {
		dabei := len(ids) == 0
		for _, id := range ids {
			dabei = dabei || id == p.ID
		}
		if dabei {
			m.Leute[p.ID] = &Mensch{Name: p.Name, Emoji: p.Emoji, Wort: m.freiesWort()}
		}
	}
	n := len(m.Leute)
	if n < 4 {
		return "Für „Mörder des Abends“ braucht ihr mindestens vier Leute."
	}
	if anzahl < 1 {
		anzahl = 1
		if n >= 7 {
			anzahl = 2
		}
		if n >= 12 {
			anzahl = 3
		}
	}
	m.Anzahl = min(anzahl, max(1, (n-1)/3)) // sonst wäre es gleich vorbei
	l := m.ids()
	mrand.Shuffle(n, func(a, b int) { l[a], l[b] = l[b], l[a] })
	harmlos := l[m.Anzahl:]
	for _, id := range l[:m.Anzahl] {
		x := m.Leute[id]
		x.Moerder, x.Frueh = true, time.Now().Add(5*time.Minute)
		x.Spur = []string{x.Wort}
		for _, i := range mrand.Perm(len(harmlos))[:2] {
			x.Spur = append(x.Spur, m.Leute[harmlos[i]].Wort)
		}
		mrand.Shuffle(3, func(a, b int) { x.Spur[a], x.Spur[b] = x.Spur[b], x.Spur[a] })
	}
	m.RatNach = time.Now().Add(5 * time.Minute)
	g.mord = m
	g.mordBuehne("start", 25*time.Second)
	return ""
}

func (g *Game) mordBuehne(b string, d time.Duration) {
	m := g.mord
	if m.B == "" && !g.paused {
		g.pause(true)
		m.Halt = g.paused
	}
	m.B, m.Bis = b, time.Time{}
	if d > 0 {
		m.Bis = time.Now().Add(d)
	}
	m.Nr++
	m.V++
	if b == "" && m.Halt {
		m.Halt = false
		g.pause(false)
	}
}

// mordSieg liefert den Sieger, sobald es einen gibt.
func (m *Mord) sieg() string {
	mo, ha := m.lebende()
	if mo == 0 {
		return "harmlos"
	}
	if mo >= ha {
		return "moerder"
	}
	return ""
}

func (g *Game) mordEnde(sieger string) {
	m := g.mord
	m.Sieger = sieger
	for id, x := range m.Leute {
		if p := g.byID(id); p != nil && sieger != "abbruch" && x.Wie != "weg" && x.Moerder == (sieger == "moerder") {
			g.konto(p).Spiele++
		}
	}
	g.mordBuehne("ende", 0)
}

// mordZurueck beendet die Bühne oder das ganze Spiel.
func (g *Game) mordZurueck() {
	if s := g.mord.sieg(); s != "" {
		g.mordEnde(s)
		return
	}
	g.mordBuehne("", 0)
}

func (g *Game) mordRat() {
	m := g.mord
	m.RatVon, m.Wunsch = m.Wunsch, ""
	m.Wahl, m.Stimmen, m.Urteil = map[int]int{}, map[int]int{}, 0
	g.mordBuehne("rat", 3*time.Minute)
}

func (g *Game) mordWeiter() {
	m := g.mord
	switch m.B {
	case "start":
		g.mordZurueck()
	case "tot":
		if m.Danach && m.sieg() == "" {
			m.Danach = false
			g.mordRat()
			return
		}
		m.Danach = false
		g.mordZurueck()
	case "rat":
		g.mordBuehne("wahl", 90*time.Second)
	case "wahl":
		best, gleich := 0, false
		for id, x := range m.Leute {
			if v, ok := m.Wahl[id]; ok && !x.Tot {
				m.Stimmen[v]++
			}
		}
		for id, n := range m.Stimmen {
			if n > best {
				best, m.Urteil, gleich = n, id, false
			} else if n == best {
				gleich = true
			}
		}
		if gleich || best == 0 {
			m.Urteil = 0
		}
		if x := m.Leute[m.Urteil]; x != nil {
			x.Tot, x.Bekannt, x.Wie = true, true, "wahl"
		}
		m.RatNach = time.Now().Add(5 * time.Minute)
		g.mordBuehne("urteil", 20*time.Second)
	case "urteil":
		g.mordZurueck()
	case "ende":
		g.mordBuehne("", 0)
		g.mord = nil
	}
}

func (g *Game) mordTick() {
	m := g.mord
	if m == nil {
		return
	}
	if m.B != "" {
		alle := m.B == "wahl"
		for id, x := range m.Leute {
			if _, ok := m.Wahl[id]; !ok && !x.Tot {
				alle = false
			}
		}
		if alle || !m.Bis.IsZero() && time.Now().After(m.Bis) {
			g.mordWeiter()
		}
		return
	}
	if g.phase == "play" || g.phase == "intro" || g.phase == "dj" {
		return // mitten in einer Frage nicht stören
	}
	m.Neu = m.Neu[:0]
	offen := false
	for _, id := range m.ids() {
		x := m.Leute[id]
		if x.Tot && !x.Bekannt {
			offen = true
			if m.Wunsch != "" || time.Now().After(x.Meldung) {
				x.Bekannt = true
				m.Neu = append(m.Neu, id)
			}
		}
	}
	switch {
	case len(m.Neu) > 0:
		m.Danach = m.Wunsch != ""
		g.mordBuehne("tot", 14*time.Second)
	case m.Wunsch != "":
		g.mordRat()
	case !offen && m.sieg() != "": // z. B. wenn jemand entfernt wurde
		g.mordEnde(m.sieg())
	}
}

// mordWeg: Person hat die Party verlassen.
func (g *Game) mordWeg(id int) {
	if g.mord == nil || g.mord.B == "ende" {
		return
	}
	if x := g.mord.Leute[id]; x != nil && !x.Tot {
		x.Tot, x.Bekannt, x.Wie = true, true, "weg"
		g.mord.V++
	}
}

// mordNeu: später Dazugekommene sind harmlos.
func (g *Game) mordNeu(p *Player) {
	if m := g.mord; m != nil && m.B != "ende" {
		if x := m.Leute[p.ID]; x != nil {
			x.Name, x.Emoji = p.Name, p.Emoji
		} else {
			m.Leute[p.ID] = &Mensch{Name: p.Name, Emoji: p.Emoji, Wort: m.freiesWort()}
		}
		m.V++
	}
}

func (g *Game) mordZug(id int, art string, ziel int) string {
	m := g.mord
	if m == nil {
		return "Das Mörderspiel läuft nicht mehr."
	}
	ich := m.Leute[id]
	if ich == nil {
		return "Du spielst beim Mörderspiel nicht mit."
	}
	if ich.Tot {
		return "Du bist schon raus."
	}
	if art == "wahl" {
		if m.B != "wahl" {
			return "Die Abstimmung ist vorbei."
		}
		if x := m.Leute[ziel]; ziel != 0 && (x == nil || x.Tot) {
			return "Diese Person ist schon raus."
		}
		m.Wahl[id] = ziel
		m.V++
		return ""
	}
	if m.B != "" {
		return "Gerade läuft etwas am Fernseher. Warte kurz."
	}
	switch art {
	case "zuschlagen":
		if !ich.Moerder {
			return "Du bist harmlos. Nur Mörder können zuschlagen. Verrate es niemandem!"
		}
		if d := time.Until(ich.Frueh); d > 0 {
			return fmt.Sprintf("Noch nicht. Du kannst in %d Min. wieder zuschlagen.", int(d.Minutes())+1)
		}
		x := m.Leute[ziel]
		if x == nil || ziel == id {
			return "Diese Person gibt es nicht."
		}
		if x.Tot {
			return x.Name + " ist schon tot. Such dir jemand anderen."
		}
		if x.Moerder {
			return x.Name + " gehört zu euch!"
		}
		ich.Tat, ich.TatAb = ziel, time.Now()
	case "zurueck":
		if ich.Tat != 0 && ich.Moerder {
			ich.Tat = 0
		}
	case "tot":
		for _, x := range m.Leute {
			if x.Moerder && !x.Tot && x.Tat == id && time.Since(x.TatAb) < 15*time.Minute {
				ich.Tot, ich.Wie = true, "mord"
				ich.Meldung = time.Now().Add(3*time.Minute + time.Duration(mrand.Intn(300))*time.Second)
				x.Tat, x.Frueh = 0, time.Now().Add(time.Duration(m.Ruhe)*time.Minute)
				m.V++
				return ""
			}
		}
		return "Dich hat gerade niemand erwischt."
	case "rat":
		if ich.RatWeg {
			return "Du hast deine Versammlung schon verbraucht."
		}
		if m.Wunsch != "" {
			return "Gleich beginnt schon eine Versammlung."
		}
		if d := time.Until(m.RatNach); d > 0 {
			return fmt.Sprintf("Die nächste Versammlung geht erst in %d Min.", int(d.Minutes())+1)
		}
		ich.RatWeg, m.Wunsch = true, ich.Name
	default:
		return "Unbekannt"
	}
	m.V++
	return ""
}

func (g *Game) mordRoute(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Token, Art string
		ID         int
	}
	if !lies(w, r, &in) {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	p := g.players[in.Token]
	if p == nil {
		fehler(w, 401, "Nicht angemeldet")
		return
	}
	if e := g.mordZug(p.ID, in.Art, in.ID); e != "" {
		fehler(w, 400, e)
		return
	}
	antwort(w, M{"ok": true})
}

// mordInfo enthält nur, was alle wissen dürfen.
func (g *Game) mordInfo() M {
	m := g.mord
	o := M{"b": m.B, "nr": m.Nr, "anzahl": m.Anzahl, "ruhe": m.Ruhe, "rest": int64(-1), "bald": m.Wunsch != ""}
	if !m.Bis.IsZero() {
		o["rest"] = max(0, time.Until(m.Bis).Milliseconds())
	}
	leben, tote, neu := []M{}, []M{}, []M{}
	for _, id := range m.ids() {
		x := m.Leute[id]
		e := M{"id": id, "name": x.Name, "emoji": x.Emoji}
		if !x.Bekannt {
			leben = append(leben, e)
			continue
		}
		e["wort"], e["wie"] = x.Wort, x.Wie
		if x.Wie == "wahl" {
			e["moerder"] = x.Moerder
		}
		tote = append(tote, e)
		for _, n := range m.Neu {
			if n == id && m.B == "tot" {
				neu = append(neu, e)
			}
		}
	}
	o["leben"], o["tote"], o["neu"] = leben, tote, neu
	if m.B == "rat" || m.B == "wahl" {
		o["von"] = m.RatVon
		sp := [][]string{}
		for _, id := range m.ids() {
			if x := m.Leute[id]; x.Moerder && !x.Tot {
				sp = append(sp, x.Spur)
			}
		}
		sort.Slice(sp, func(a, b int) bool { return strings.Join(sp[a], "") < strings.Join(sp[b], "") }) // Reihenfolge verrät nichts
		n := 0
		for id := range m.Wahl {
			if x := m.Leute[id]; x != nil && !x.Tot {
				n++
			}
		}
		o["spur"], o["gewaehlt"] = sp, n
	}
	if m.B == "urteil" {
		st := []M{}
		for id, n := range m.Stimmen {
			name := "Niemand"
			if x := m.Leute[id]; x != nil {
				name = x.Emoji + " " + x.Name
			}
			st = append(st, M{"name": name, "n": n})
		}
		sort.Slice(st, func(a, b int) bool {
			if st[a]["n"].(int) != st[b]["n"].(int) {
				return st[a]["n"].(int) > st[b]["n"].(int)
			}
			return st[a]["name"].(string) < st[b]["name"].(string)
		})
		o["stimmen"] = st
		if x := m.Leute[m.Urteil]; x != nil {
			o["urteil"] = M{"name": x.Name, "emoji": x.Emoji, "moerder": x.Moerder, "wort": x.Wort}
		}
	}
	if m.B == "ende" {
		al := []M{}
		for _, id := range m.ids() {
			x := m.Leute[id]
			al = append(al, M{"name": x.Name, "emoji": x.Emoji, "moerder": x.Moerder, "wort": x.Wort, "tot": x.Tot, "wie": x.Wie})
		}
		o["sieger"], o["alle"] = m.Sieger, al
	}
	return o
}

func (g *Game) mordMein(id int) M {
	o := g.mordInfo()
	o["selbst"] = id
	x := g.mord.Leute[id]
	if x == nil {
		return o
	}
	ich := M{"moerder": x.Moerder, "wort": x.Wort, "tot": x.Tot, "bekannt": x.Bekannt, "wie": x.Wie, "ratweg": x.RatWeg}
	if x.Moerder {
		pa := []string{}
		for _, i := range g.mord.ids() {
			if y := g.mord.Leute[i]; i != id && y.Moerder {
				pa = append(pa, y.Name)
			}
		}
		ich["partner"], ich["tat"] = pa, x.Tat
		ich["warte"] = max(0, int(time.Until(x.Frueh).Seconds()+59)/60)
	}
	if v, ok := g.mord.Wahl[id]; ok {
		ich["wahl"] = v
	}
	o["ich"] = ich
	return o
}

/* Sicherung: Der Fernseher hebt den Spielstand verschlüsselt auf, falls der Server neu startet. */

type mordSicher struct {
	Spieler map[string]Player
	NextID  int
	Mord    *Mord
}

func (g *Game) mordSchloss() cipher.AEAD {
	k := sha256.Sum256([]byte("mord|" + g.pin + "|" + g.extern))
	b, _ := aes.NewCipher(k[:])
	a, _ := cipher.NewGCM(b)
	return a
}

func (g *Game) mordSichern() string {
	if g.mord == nil || g.pin == "" {
		return ""
	}
	s := mordSicher{map[string]Player{}, g.nextID, g.mord}
	for t, p := range g.players {
		s.Spieler[t] = *p
	}
	b, err := json.Marshal(s)
	if err != nil {
		return ""
	}
	a := g.mordSchloss()
	n := make([]byte, a.NonceSize())
	rand.Read(n)
	return base64.StdEncoding.EncodeToString(a.Seal(n, n, b, nil))
}

func (g *Game) mordLaden(t string) bool {
	if g.mord != nil || g.pin == "" || g.phase != "lobby" {
		return false
	}
	b, err := base64.StdEncoding.DecodeString(t)
	a := g.mordSchloss()
	if err != nil || len(b) < a.NonceSize() {
		return false
	}
	if b, err = a.Open(nil, b[:a.NonceSize()], b[a.NonceSize():], nil); err != nil {
		return false
	}
	var s mordSicher
	if json.Unmarshal(b, &s) != nil || s.Mord == nil || s.Mord.B == "ende" {
		return false
	}
	// Wer sich inzwischen neu angemeldet hat, bekommt eine neue Nummer oder über den Namen die alte zurück.
	next := max(s.NextID, g.nextID)
	neu := []*Player{}
	for _, p := range g.players {
		next++
		p.ID = next
		neu = append(neu, p)
	}
	for tok, alt := range s.Spieler {
		if g.players[tok] != nil {
			g.players[tok].ID = alt.ID
			continue
		}
		gefunden := false
		for _, p := range neu {
			if strings.EqualFold(p.Name, alt.Name) {
				p.ID, gefunden = alt.ID, true
			}
		}
		if !gefunden {
			q := alt
			q.Seen = time.Time{}
			g.players[tok] = &q
		}
	}
	g.nextID, g.mord = next, s.Mord
	g.mord.Halt = false
	for _, p := range neu {
		g.mordNeu(p)
	}
	g.mord.V++
	return true
}
