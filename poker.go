package main

import (
	"fmt"
	mrand "math/rand"
	"net/http"
	"sort"
	"strings"
	"time"
)

// Texas Hold'em: eigene Karten auf dem Handy, Tisch auf dem Fernseher.
// Alle starten mit startChips, am Ende werden die Chips zu Punkten.
const (
	pokerPlaetze = 20
	pokerBlind   = 50 // Big Blind am Anfang, verdoppelt sich alle 3 Hände
	pokerGesamt  = 20 * time.Minute
	pokerAtem    = 1500 * time.Millisecond // kurze Pause vor den nächsten Karten
)

type Sitz struct {
	id          int
	name, emoji string
	chips       int
	bet         int    // Einsatz in der laufenden Setzrunde
	ges         int    // Einsatz in der ganzen Hand
	karten      [2]int // 0..51: Farbe*13 + Wert (0 = Zwei, 12 = Ass)
	im          bool   // hat in dieser Hand Karten bekommen
	fold        bool
	dran        bool // hat in dieser Setzrunde schon gehandelt
	stufe       int  // Höchsteinsatz bei der letzten eigenen Aktion
	offen       bool
	weg         bool // von der Spielleitung entfernt
	akt, hand   string
	gew         int
}

type Poker struct {
	sitze       []*Sitz
	stapel      []int
	tisch       []int
	dealer      int
	sb, bb      int // Plätze
	blind       int
	hand, letzt int
	am          int
	nr          int    // zählt jeden Zug, schützt vor doppeltem Tippen
	hoch        int    // höchster Einsatz der Setzrunde
	schritt     int    // kleinste erlaubte Erhöhung
	status      string // zug, karten, ende
	seit, bis   time.Time
	zeit        time.Duration
	text        string
}

/* ---------- Karten bewerten ---------- */

var pokerKurz = []string{"2", "3", "4", "5", "6", "7", "8", "9", "10", "B", "D", "K", "A"}
var pokerEin = []string{"Zwei", "Drei", "Vier", "Fünf", "Sechs", "Sieben", "Acht", "Neun", "Zehn", "Bube", "Dame", "König", "Ass"}
var pokerMehr = []string{"Zweier", "Dreier", "Vierer", "Fünfer", "Sechser", "Siebener", "Achter", "Neuner", "Zehner", "Buben", "Damen", "Könige", "Asse"}

func kartenText(k []int) []string {
	out := []string{}
	for _, c := range k {
		out = append(out, pokerKurz[c%13]+farben[c/13])
	}
	return out
}

// strasse liefert die höchste Karte der Straße oder -1. Das Ass zählt auch als Eins.
func strasse(maske int) int {
	for h := 12; h >= 4; h-- {
		if maske>>(h-4)&31 == 31 {
			return h
		}
	}
	if maske&15 == 15 && maske>>12&1 == 1 {
		return 3
	}
	return -1
}

// bewerte findet das beste Blatt aus 2 bis 7 Karten. Größere Zahl = besseres Blatt.
func bewerte(k []int) (int, string) {
	var anz [13]int
	var farbe [4][]int
	maske := 0
	s := append([]int{}, k...)
	sort.Slice(s, func(a, b int) bool { return s[a]%13 > s[b]%13 })
	for _, c := range s {
		anz[c%13]++
		farbe[c/13] = append(farbe[c/13], c%13)
		maske |= 1 << (c % 13)
	}
	wert := func(art int, r ...int) int {
		for i := 0; i < 5; i++ {
			art <<= 4
			if i < len(r) {
				art |= r[i]
			}
		}
		return art
	}
	// rest: die n höchsten Einzelkarten außer den genannten Werten
	rest := func(n int, ohne ...int) []int {
		var r []int
		for v := 12; v >= 0 && len(r) < n; v-- {
			ok := anz[v] > 0
			for _, o := range ohne {
				ok = ok && v != o
			}
			if ok {
				r = append(r, v)
			}
		}
		return r
	}
	var flush []int
	for _, f := range farbe {
		if len(f) >= 5 {
			flush = f
		}
	}
	if flush != nil {
		m := 0
		for _, v := range flush {
			m |= 1 << v
		}
		if h := strasse(m); h == 12 {
			return wert(8, h), "Royal Flush"
		} else if h >= 0 {
			return wert(8, h), "Straight Flush bis " + pokerEin[h]
		}
	}
	var vier, drei, zwei []int
	for v := 12; v >= 0; v-- {
		switch anz[v] {
		case 4:
			vier = append(vier, v)
		case 3:
			drei = append(drei, v)
		case 2:
			zwei = append(zwei, v)
		}
	}
	if len(vier) > 0 {
		return wert(7, append([]int{vier[0]}, rest(1, vier[0])...)...), "Vierling " + pokerMehr[vier[0]]
	}
	if len(drei) > 0 && len(drei)+len(zwei) > 1 {
		p := -1
		if len(drei) > 1 {
			p = drei[1]
		}
		if len(zwei) > 0 {
			p = max(p, zwei[0])
		}
		return wert(6, drei[0], p), "Full House: " + pokerMehr[drei[0]] + " und " + pokerMehr[p]
	}
	if flush != nil {
		return wert(5, flush[:5]...), "Flush bis " + pokerEin[flush[0]]
	}
	if h := strasse(maske); h >= 0 {
		return wert(4, h), "Straße bis " + pokerEin[h]
	}
	if len(drei) > 0 {
		return wert(3, append([]int{drei[0]}, rest(2, drei[0])...)...), "Drilling " + pokerMehr[drei[0]]
	}
	if len(zwei) > 1 {
		return wert(2, append([]int{zwei[0], zwei[1]}, rest(1, zwei[0], zwei[1])...)...), "Zwei Paare: " + pokerMehr[zwei[0]] + " und " + pokerMehr[zwei[1]]
	}
	if len(zwei) > 0 {
		return wert(1, append([]int{zwei[0]}, rest(3, zwei[0])...)...), "Paar " + pokerMehr[zwei[0]]
	}
	r := rest(5)
	return wert(0, r...), "Höchste Karte " + pokerEin[r[0]]
}

/* ---------- Tisch ---------- */

func (s *Sitz) lebt() bool  { return s.im && !s.fold }
func (s *Sitz) kann() bool  { return s.lebt() && s.chips > 0 }
func (s *Sitz) alle() []int { return []int{s.karten[0], s.karten[1]} }

func (s *Sitz) zahle(n int) {
	n = min(n, s.chips)
	s.chips -= n
	s.bet += n
	s.ges += n
}

func (p *Poker) zaehle(f func(*Sitz) bool) int {
	n := 0
	for _, s := range p.sitze {
		if f(s) {
			n++
		}
	}
	return n
}

func (p *Poker) naechster(ab int, f func(*Sitz) bool) int {
	for i := 1; i <= len(p.sitze); i++ {
		if j := (ab + i) % len(p.sitze); f(p.sitze[j]) {
			return j
		}
	}
	return -1
}

func (p *Poker) pot() int {
	n := 0
	for _, s := range p.sitze {
		n += s.ges
	}
	return n
}

func (p *Poker) darfErhoehen(s *Sitz) bool {
	andere := p.zaehle(func(o *Sitz) bool { return o != s && o.kann() })
	return andere > 0 && s.bet+s.chips > p.hoch && (!s.dran || p.hoch-s.stufe >= p.schritt)
}

func (g *Game) pokerStart() {
	p := &Poker{letzt: g.runden("poker"), blind: pokerBlind}
	g.poker = p
	l := g.liste()
	mrand.Shuffle(len(l), func(a, b int) { l[a], l[b] = l[b], l[a] })
	g.pokerPlatz(l)
	p.dealer = len(p.sitze) - 1
	g.pokerHand()
}

// pokerPlatz setzt alle an den Tisch, die noch keinen Platz hatten.
func (g *Game) pokerPlatz(l []*Player) {
	p := g.poker
	da := map[int]bool{}
	for _, s := range p.sitze {
		da[s.id] = true
	}
	for _, x := range l {
		if !da[x.ID] && p.zaehle(func(s *Sitz) bool { return s.chips > 0 }) < pokerPlaetze {
			p.sitze = append(p.sitze, &Sitz{id: x.ID, name: x.Name, emoji: x.Emoji, chips: startChips})
		}
	}
}

func (g *Game) pokerHand() {
	p := g.poker
	g.pokerPlatz(g.liste())
	wach := func(s *Sitz) bool {
		x := g.byID(s.id)
		return s.chips > 0 && x != nil && da(x)
	}
	if p.zaehle(wach) < 2 { // Handys schlafen: dann lieber alle mitspielen lassen
		wach = func(s *Sitz) bool { return s.chips > 0 }
	}
	if p.zaehle(wach) < 2 {
		g.pokerEnde()
		return
	}
	for _, s := range p.sitze {
		*s = Sitz{id: s.id, name: s.name, emoji: s.emoji, chips: s.chips, weg: s.weg, im: wach(s)}
	}
	im := func(s *Sitz) bool { return s.im }
	p.hand++
	if p.hand > 1 && (p.hand-1)%3 == 0 {
		p.blind *= 2
	}
	p.stapel, p.tisch = mrand.Perm(52), nil
	for _, s := range p.sitze {
		if s.im {
			s.karten = [2]int{p.karte(), p.karte()}
		}
	}
	p.dealer = p.naechster(p.dealer, im)
	p.sb = p.dealer // zu zweit zahlt der Geber den Small Blind
	if p.zaehle(im) > 2 {
		p.sb = p.naechster(p.dealer, im)
	}
	p.bb = p.naechster(p.sb, im)
	p.sitze[p.sb].zahle(p.blind / 2)
	p.sitze[p.bb].zahle(p.blind)
	p.hoch, p.schritt, p.am = p.blind, p.blind, p.bb
	p.text = fmt.Sprintf("Hand %d: Die Karten sind verteilt", p.hand)
	g.pokerWeiter()
}

func (p *Poker) karte() int {
	k := p.stapel[0]
	p.stapel = p.stapel[1:]
	return k
}

func (p *Poker) warte(status string, d time.Duration) {
	p.status, p.seit, p.zeit, p.bis = status, time.Now(), d, time.Time{}
	if d > 0 {
		p.bis = p.seit.Add(d)
	}
}

// pokerWeiter gibt den Zug weiter oder beendet die Setzrunde.
func (g *Game) pokerWeiter() {
	p := g.poker
	if p.zaehle((*Sitz).lebt) <= 1 {
		g.pokerAbrechnen()
		return
	}
	koennen := p.zaehle((*Sitz).kann)
	if koennen == 1 { // alle anderen sind All-in: mehr als deren Einsatz ist nicht nötig
		p.hoch = 0
		for _, s := range p.sitze {
			if s.lebt() && !s.kann() {
				p.hoch = max(p.hoch, s.bet)
			}
		}
	}
	n := p.naechster(p.am, func(s *Sitz) bool {
		return s.kann() && (s.bet < p.hoch || !s.dran && koennen > 1)
	})
	if n >= 0 {
		p.am = n
		p.nr++
		d := 30 * time.Second
		if p.zaehle((*Sitz).lebt) > 8 {
			d = 20 * time.Second
		}
		p.warte("zug", d)
		return
	}
	p.zurueck()
	if koennen <= 1 {
		for _, s := range p.sitze {
			s.offen = s.offen || s.lebt()
		}
		p.text = "All-in! Die Karten liegen offen"
	}
	p.am = -1
	p.warte("karten", pokerAtem)
}

// zurueck gibt den Teil eines Einsatzes zurück, den niemand mitgegangen ist.
func (p *Poker) zurueck() {
	var top *Sitz
	zweit := 0
	for _, s := range p.sitze {
		if top == nil || s.ges > top.ges {
			if top != nil {
				zweit = max(zweit, top.ges)
			}
			top = s
		} else {
			zweit = max(zweit, s.ges)
		}
	}
	if top != nil && top.lebt() && top.ges > zweit {
		d := top.ges - zweit
		top.chips, top.ges, top.bet = top.chips+d, top.ges-d, max(0, top.bet-d)
	}
}

func (g *Game) pokerKarten() {
	p := g.poker
	if len(p.tisch) == 5 || p.zaehle((*Sitz).lebt) <= 1 {
		g.pokerAbrechnen()
		return
	}
	n := 1
	p.text = map[int]string{0: "Der Flop", 3: "Der Turn", 4: "Der River"}[len(p.tisch)]
	if len(p.tisch) == 0 {
		n = 3
	}
	for ; n > 0; n-- {
		p.tisch = append(p.tisch, p.karte())
	}
	p.hoch, p.schritt = 0, p.blind
	for _, s := range p.sitze {
		s.bet, s.stufe, s.dran = 0, 0, false
		if s.kann() {
			s.akt = ""
		}
	}
	if p.zaehle((*Sitz).kann) <= 1 {
		p.warte("karten", 2500*time.Millisecond)
		return
	}
	p.am = p.dealer
	g.pokerWeiter()
}

type Topf struct {
	n   int
	wer []*Sitz
}

// toepfe teilt den Pot in Haupt- und Nebenpots auf.
func (p *Poker) toepfe() []Topf {
	var stufen []int
	for _, s := range p.sitze {
		if s.lebt() && s.ges > 0 {
			stufen = append(stufen, s.ges)
		}
	}
	sort.Ints(stufen)
	var out []Topf
	vor := 0
	for i, st := range stufen {
		if st == vor {
			continue
		}
		t := Topf{}
		for _, s := range p.sitze {
			t.n += max(0, min(s.ges, st)-vor)
			if i == len(stufen)-1 || stufen[len(stufen)-1] == st {
				t.n += max(0, s.ges-st) // Rest von Leuten, die ausgestiegen sind
			}
			if s.lebt() && s.ges >= st {
				t.wer = append(t.wer, s)
			}
		}
		out = append(out, t)
		vor = st
	}
	return out
}

func (g *Game) pokerAbrechnen() {
	p := g.poker
	p.zurueck()
	pot := p.pot()
	switch p.zaehle((*Sitz).lebt) {
	case 0: // alle entfernt: Einsätze zurück
		for _, s := range p.sitze {
			if !s.weg {
				s.chips += s.ges
			}
		}
		p.text = "Diese Hand hat niemand gewonnen"
	case 1:
		s := p.sitze[p.naechster(0, (*Sitz).lebt)]
		s.chips, s.gew = s.chips+pot, pot
		p.text = fmt.Sprintf("%s gewinnt %d, alle anderen sind ausgestiegen", g.pokerName(s), pot)
	default:
		wert := map[*Sitz]int{}
		for _, s := range p.sitze {
			if s.lebt() {
				s.offen = true
				wert[s], s.hand = bewerte(append(s.alle(), p.tisch...))
			}
		}
		for _, t := range p.toepfe() {
			best := -1
			for _, s := range t.wer {
				best = max(best, wert[s])
			}
			var sieger []*Sitz
			for i := 1; i <= len(p.sitze); i++ { // ab links vom Geber, wegen übriger Chips
				s := p.sitze[(p.dealer+i)%len(p.sitze)]
				for _, x := range t.wer {
					if x == s && wert[s] == best {
						sieger = append(sieger, s)
					}
				}
			}
			for i, s := range sieger {
				n := t.n / len(sieger)
				if i < t.n%len(sieger) {
					n++
				}
				s.gew += n
				s.chips += n
			}
		}
		var l []*Sitz
		for _, s := range p.sitze {
			if s.gew > 0 {
				l = append(l, s)
			}
		}
		sort.SliceStable(l, func(a, b int) bool { return l[a].gew > l[b].gew })
		var tx []string
		for i, s := range l {
			if i < 3 {
				tx = append(tx, fmt.Sprintf("%s gewinnt %d mit %s", g.pokerName(s), s.gew, s.hand))
			}
		}
		p.text = strings.Join(tx, " · ")
	}
	for _, s := range p.sitze {
		s.ges, s.bet = 0, 0
	}
	p.am = -1
	d := time.Duration(0)
	if g.set.Auto {
		d = 11 * time.Second
	}
	p.warte("ende", d)
}

func (g *Game) pokerSchluss() bool {
	p := g.poker
	return p.hand >= p.letzt || time.Since(g.begin) > pokerGesamt || p.zaehle(func(s *Sitz) bool { return s.chips > 0 }) < 2
}

func (g *Game) pokerNaechste() {
	if g.pokerSchluss() {
		g.pokerEnde()
	} else {
		g.pokerHand()
	}
}

// pokerEnde beendet das Spiel. Läuft noch eine Hand, gehen die Einsätze zurück.
func (g *Game) pokerEnde() {
	for _, s := range g.poker.sitze {
		s.chips, s.ges, s.bet = s.chips+s.ges, 0, 0
	}
	g.poker.status = "ende"
	g.werte()
	g.verbuche()
	d := time.Duration(0)
	if g.set.Auto {
		d = 12 * time.Second
	}
	g.wechsel("reveal", d)
}

func (g *Game) pokerName(s *Sitz) string {
	if x := g.byID(s.id); x != nil {
		s.name, s.emoji = x.Name, x.Emoji
	}
	return s.name
}

func (g *Game) pokerZeitUm() {
	p := g.poker
	s := p.sitze[p.am]
	if s.bet < p.hoch {
		s.fold, s.akt = true, "Zeit um"
	} else {
		s.dran, s.stufe, s.akt = true, p.hoch, "Check"
	}
	g.pokerWeiter()
}

func (g *Game) pokerTick() {
	p := g.poker
	neu := false
	for i, s := range p.sitze {
		if g.byID(s.id) == nil && !s.weg {
			s.weg, s.chips = true, 0
			if s.lebt() && p.status != "ende" {
				s.fold = true
				neu = neu || p.status == "zug" && (i == p.am || p.zaehle((*Sitz).lebt) <= 1)
			}
		}
	}
	if neu {
		g.pokerWeiter()
		return
	}
	if p.status == "zug" {
		if x := g.byID(p.sitze[p.am].id); x != nil && !da(x) && time.Since(p.seit) > 10*time.Second {
			g.pokerZeitUm() // Handy ist weg: nicht die ganze Runde warten lassen
			return
		}
	}
	if p.bis.IsZero() || time.Now().Before(p.bis) {
		return
	}
	switch p.status {
	case "zug":
		g.pokerZeitUm()
	case "karten":
		g.pokerKarten()
	case "ende":
		g.pokerNaechste()
	}
}

// pokerSchalte: „Weiter“ der Spielleitung.
func (g *Game) pokerSchalte() {
	p := g.poker
	switch {
	case p.status == "ende" && time.Since(p.seit) > time.Second:
		g.pokerNaechste()
	case p.status == "zug" && time.Since(p.seit) > 5*time.Second:
		g.pokerZeitUm()
	}
}

func (g *Game) pokerZug(id, nr int, art string, n int) string {
	p := g.poker
	if art == "zeigen" {
		for _, s := range p.sitze {
			if s.id == id && s.im && p.status == "ende" {
				s.offen = true
				_, s.hand = bewerte(append(s.alle(), p.tisch...))
				return ""
			}
		}
		return "Das geht gerade nicht."
	}
	if p.status != "zug" || p.sitze[p.am].id != id || nr != p.nr {
		return "Du bist gerade nicht dran."
	}
	s := p.sitze[p.am]
	switch art {
	case "raus":
		s.fold, s.akt = true, "Ausgestiegen"
	case "mit":
		s.akt = "Check"
		if s.bet < p.hoch {
			s.zahle(p.hoch - s.bet)
			s.akt = "Geht mit"
		}
	case "hoch":
		ganz := s.bet + s.chips
		if !p.darfErhoehen(s) {
			return "Erhöhen ist gerade nicht möglich."
		}
		if n <= p.hoch || n > ganz || n < p.hoch+p.schritt && n != ganz {
			return "Dieser Einsatz geht nicht."
		}
		s.akt = fmt.Sprintf("Erhöht auf %d", n)
		if p.hoch == 0 {
			s.akt = fmt.Sprintf("Setzt %d", n)
		}
		p.schritt = max(p.schritt, n-p.hoch)
		s.zahle(n - s.bet)
		p.hoch = n
	default:
		return "Das geht gerade nicht."
	}
	if s.chips == 0 && !s.fold {
		s.akt = "All-in!"
	}
	s.dran, s.stufe = true, p.hoch
	p.text = g.pokerName(s) + ": " + s.akt
	g.pokerWeiter()
	return ""
}

/* ---------- Ausgabe ---------- */

// pokerInfo enthält nur, was alle sehen dürfen. Verdeckte Karten stehen hier nie drin.
func (g *Game) pokerInfo() M {
	p := g.poker
	now := time.Now()
	if g.paused {
		now = g.pausedAt
	}
	bis := int64(-1)
	if !p.bis.IsZero() {
		bis = max(0, p.bis.Sub(now).Milliseconds())
	}
	m := M{"status": p.status, "hand": p.hand, "von": p.letzt, "blind": p.blind, "pot": p.pot(), "tisch": kartenText(p.tisch), "nr": p.nr,
		"bis": bis, "zeit": p.zeit.Milliseconds(), "text": p.text, "am": 0, "name": "", "knopf": "Nächste Hand"}
	if p.status == "zug" {
		m["am"], m["name"] = p.sitze[p.am].id, g.pokerName(p.sitze[p.am])
	}
	if g.pokerSchluss() {
		m["knopf"] = "Zur Auswertung"
	}
	l := []M{}
	for i, s := range p.sitze {
		if s.weg {
			continue
		}
		rolle := ""
		if s.im {
			switch i {
			case p.dealer:
				rolle = "D"
			case p.sb:
				rolle = "SB"
			case p.bb:
				rolle = "BB"
			}
		}
		x := M{"id": s.id, "name": g.pokerName(s), "emoji": s.emoji, "chips": s.chips, "bet": s.bet, "im": s.im, "fold": s.fold, "akt": s.akt, "gew": s.gew, "rolle": rolle}
		if s.offen {
			_, h := bewerte(append(s.alle(), p.tisch...))
			x["karten"], x["blatt"] = kartenText(s.alle()), h
		}
		l = append(l, x)
	}
	m["sitze"] = l
	return m
}

// pokerMein: die eigenen Karten und Möglichkeiten, nur fürs eigene Handy.
func (g *Game) pokerMein(id int) M {
	p := g.poker
	for i, s := range p.sitze {
		if s.id != id {
			continue
		}
		m := M{"chips": s.chips, "im": s.im, "fold": s.fold, "offen": s.offen, "gew": s.gew, "bet": s.bet, "dran": p.status == "zug" && i == p.am}
		if s.im {
			_, h := bewerte(append(s.alle(), p.tisch...))
			m["karten"], m["blatt"] = kartenText(s.alle()), h
		}
		if m["dran"] == true {
			ganz := s.bet + s.chips
			m["call"], m["darf"], m["max"], m["min"], m["hoch"] = min(s.chips, max(0, p.hoch-s.bet)), p.darfErhoehen(s), ganz, min(ganz, p.hoch+p.schritt), p.hoch
		}
		return m
	}
	return nil
}

func (g *Game) pokerRoute(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Token, Art  string
		Step, Nr, N int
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
	p.Seen = time.Now()
	if g.phase != "poker" || in.Step != g.step || g.paused {
		fehler(w, 409, "Das geht gerade nicht.")
		return
	}
	if e := g.pokerZug(p.ID, in.Nr, in.Art, in.N); e != "" {
		fehler(w, 409, e)
		return
	}
	antwort(w, M{"ok": true})
}
