package main

import (
	"fmt"
	mrand "math/rand"
	"net/http"
	"sort"
	"strings"
	"time"
)

// Glücksrad: reihum drehen, Buchstaben raten, lösen.
// Sonderfelder: -1 Bankrott, 0 Aussetzen.
var radFelder = []int{50, 200, 100, -1, 250, 150, 100, 500, 0, 150, 300, 200}

const (
	radBonus   = 300
	radDrehung = 4500 * time.Millisecond
	radZeit    = 25 * time.Second
	radGesamt  = 7 * time.Minute
)

type Rad struct {
	kat, wort string
	benutzt   map[rune]bool
	reihe     []int
	am        int
	status    string        // start, startdreht, reihe (Startrunde), dann drehen, dreht, buchstabe, fertig
	offen     []int         // Startrunde: wer noch drehen muss
	wurf      map[int][]int // Startrunde: gedrehte Zahlen, mehrere bei Gleichstand
	feld      int
	drehNr    int
	bis       time.Time
	stand     map[int]int
	text      string
}

const (
	radStartFelder = 24 // Startrunde: Zahlen 1 bis 24
	radStartZeit   = 10 * time.Second
	radStartDreh   = 3 * time.Second
)

const radAlphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZÄÖÜ"

func radGross(s string) string { return strings.ToUpper(strings.ReplaceAll(s, "ß", "ss")) }

func (r *Rad) brett() (string, bool) {
	fertig := true
	var b strings.Builder
	for _, c := range r.wort {
		if strings.ContainsRune(radAlphabet, c) && !r.benutzt[c] {
			b.WriteRune('_')
			fertig = false
		} else {
			b.WriteRune(c)
		}
	}
	return b.String(), fertig
}

func radNorm(s string) string {
	s = strings.NewReplacer("Ä", "AE", "Ö", "OE", "Ü", "UE").Replace(radGross(s))
	return strings.Map(func(c rune) rune {
		if c >= 'A' && c <= 'Z' {
			return c
		}
		return -1
	}, s)
}

func (g *Game) radStart() {
	it := g.items[g.idx]
	r := &Rad{kat: it.A, wort: radGross(it.B), benutzt: map[rune]bool{}, stand: map[int]int{}, status: "drehen", bis: time.Now().Add(radZeit)}
	g.rad = r
	r.am = -1
	if !it.First && len(g.radFolge) > 0 {
		// Beim nächsten Rätsel bleibt die Reihenfolge, es beginnt die nächste Person.
		r.reihe = append([]int{}, g.radFolge...)
		g.radErst++
		r.am = (g.radErst + len(r.reihe) - 1) % len(r.reihe)
		g.radNaechste("Gleiche Reihenfolge wie eben")
		return
	}
	g.radErst = 0
	for _, p := range g.liste() {
		r.reihe = append(r.reihe, p.ID)
	}
	if len(r.reihe) < 2 {
		g.radFolge = append([]int{}, r.reihe...)
		g.radNaechste("Los geht’s!")
		return
	}
	r.offen, r.wurf = append([]int{}, r.reihe...), map[int][]int{}
	g.radStartDran("Wer fängt an? Alle drehen einmal, die höchste Zahl beginnt.")
}

// wer ist gerade an der Reihe?
func (r *Rad) wer() int {
	if len(r.offen) > 0 {
		return r.offen[0]
	}
	return r.reihe[max(0, r.am)]
}

func (r *Rad) start() bool {
	return r.status == "start" || r.status == "startdreht" || r.status == "reihe"
}

func (g *Game) radStartDran(text string) {
	r := g.rad
	for len(r.offen) > 0 && g.byID(r.offen[0]) == nil {
		r.offen = r.offen[1:]
	}
	if len(r.offen) == 0 {
		g.radStartAuswerten()
		return
	}
	d := radStartZeit
	if !da(g.byID(r.offen[0])) {
		d = time.Second // Handy schläft: das Rad dreht von selbst
	}
	r.status, r.text, r.bis = "start", text, time.Now().Add(d)
}

func (g *Game) radStartWurf() {
	r := g.rad
	r.feld = mrand.Intn(radStartFelder)
	r.drehNr++
	r.status, r.bis, r.text = "startdreht", time.Now().Add(radStartDreh), g.radName()+" dreht das Rad"
}

// mehr: hat a höher gedreht als b? Spätere Würfe zählen nur bei Gleichstand.
func (r *Rad) mehr(a, b int) int {
	x, y := r.wurf[a], r.wurf[b]
	for i := 0; i < len(x) && i < len(y); i++ {
		if x[i] != y[i] {
			return x[i] - y[i]
		}
	}
	return 0
}

func (g *Game) radStartAuswerten() {
	r := g.rad
	da := []int{}
	for _, id := range r.reihe {
		if g.byID(id) != nil {
			da = append(da, id)
		}
	}
	sort.SliceStable(da, func(a, b int) bool { return r.mehr(da[a], da[b]) > 0 })
	namen := []string{}
	for i, id := range da {
		if i > 0 && r.mehr(da[i-1], id) == 0 || i+1 < len(da) && r.mehr(id, da[i+1]) == 0 {
			r.offen = append(r.offen, id)
			namen = append(namen, g.byID(id).Name)
		}
	}
	if len(r.offen) > 0 {
		g.radStartDran("Gleichstand! Nochmal drehen: " + strings.Join(namen, ", "))
		return
	}
	if len(da) == 0 {
		g.radEnde()
		return
	}
	r.reihe = da
	g.radFolge = append([]int{}, da...)
	r.am = 0
	r.status, r.bis = "reihe", time.Now().Add(6*time.Second)
	r.text = g.byID(da[0]).Name + " fängt an!"
}

func (g *Game) radNaechste(text string) {
	r := g.rad
	dabei := map[int]bool{}
	for _, id := range r.reihe {
		dabei[id] = true
	}
	for _, p := range g.liste() { // wer später dazukommt, stellt sich hinten an
		if !dabei[p.ID] {
			r.reihe = append(r.reihe, p.ID)
		}
	}
	for i := 1; i <= len(r.reihe); i++ {
		j := (r.am + i) % len(r.reihe)
		if p := g.byID(r.reihe[j]); p != nil && (da(p) || i == len(r.reihe)) {
			r.am = j
			break
		}
	}
	r.status, r.text, r.bis = "drehen", text, time.Now().Add(radZeit)
}

func (g *Game) radName() string {
	if p := g.byID(g.rad.wer()); p != nil {
		return p.Name
	}
	return "Jemand"
}

func (g *Game) radTick() {
	r := g.rad
	if time.Since(g.begin) > radGesamt && r.status != "dreht" && !r.start() {
		g.radEnde()
		return
	}
	if time.Now().Before(r.bis) {
		return
	}
	n := g.radName()
	switch r.status {
	case "start":
		g.radStartWurf()
	case "startdreht":
		id := r.offen[0]
		r.wurf[id] = append(r.wurf[id], r.feld+1)
		r.offen = r.offen[1:]
		g.radStartDran(fmt.Sprintf("%s hat eine %d gedreht.", n, r.feld+1))
	case "reihe":
		r.am = -1
		g.begin = time.Now() // die Startrunde zählt nicht zur Spielzeit
		g.radNaechste("Los geht’s!")
	case "dreht":
		switch f := radFelder[r.feld]; f {
		case -1:
			r.stand[r.reihe[r.am]] = 0
			g.radNaechste("Bankrott! " + n + " verliert alles.")
		case 0:
			g.radNaechste("Aussetzen! " + n + " muss warten.")
		default:
			r.status, r.bis = "buchstabe", time.Now().Add(radZeit)
			r.text = fmt.Sprintf("%d Punkte pro Buchstabe", f)
		}
	case "fertig":
		g.radEnde()
	default:
		g.radNaechste("Zu langsam, " + n + "!")
	}
}

func (g *Game) radEnde() {
	g.werte()
	g.verbuche()
	d := time.Duration(0)
	if g.set.Auto {
		d = 10 * time.Second
	}
	g.wechsel("reveal", d)
}

func (g *Game) radFertig() {
	r := g.rad
	id := r.reihe[r.am]
	r.stand[id] += radBonus
	for _, c := range r.wort {
		r.benutzt[c] = true
	}
	r.status, r.bis = "fertig", time.Now().Add(3*time.Second)
	r.text = fmt.Sprintf("%s löst auf und bekommt %d Punkte extra!", g.radName(), radBonus)
}

func (g *Game) radZug(id int, art, text string) string {
	r := g.rad
	if r.wer() != id {
		return "Du bist gerade nicht dran."
	}
	n := g.radName()
	switch {
	case art == "drehen" && r.status == "start":
		g.radStartWurf()
	case art == "drehen" && r.status == "drehen":
		r.feld = mrand.Intn(len(radFelder))
		r.drehNr++
		r.status, r.bis, r.text = "dreht", time.Now().Add(radDrehung), n+" dreht das Rad"
	case art == "buchstabe" && r.status == "buchstabe":
		c := []rune(radGross(strings.TrimSpace(text)))
		if len(c) != 1 || !strings.ContainsRune(radAlphabet, c[0]) || r.benutzt[c[0]] {
			return "Diesen Buchstaben gibt es nicht mehr."
		}
		r.benutzt[c[0]] = true
		k := strings.Count(r.wort, string(c))
		if k == 0 {
			g.radNaechste(fmt.Sprintf("Kein %c dabei.", c[0]))
			return ""
		}
		plus := k * radFelder[r.feld]
		r.stand[id] += plus
		if _, fertig := r.brett(); fertig {
			g.radFertig()
			return ""
		}
		r.status, r.bis = "drehen", time.Now().Add(radZeit)
		r.text = fmt.Sprintf("%d-mal %c: %d Punkte für %s", k, c[0], plus, n)
	case art == "loesen" && r.status == "drehen":
		if radNorm(text) == "" {
			return "Bitte gib die Lösung ein."
		}
		if radNorm(text) == radNorm(r.wort) {
			g.radFertig()
		} else {
			g.radNaechste("„" + kuerze(text, 30) + "“ ist leider falsch.")
		}
	default:
		return "Das geht gerade nicht."
	}
	return ""
}

func (g *Game) radStand() []M {
	l := []M{}
	for _, id := range g.rad.reihe {
		if p := g.byID(id); p != nil {
			l = append(l, M{"id": id, "v": g.rad.stand[id]})
		}
	}
	sort.SliceStable(l, func(a, b int) bool { return l[a]["v"].(int) > l[b]["v"].(int) })
	return l
}

func (g *Game) radInfo() M {
	r := g.rad
	b, _ := r.brett()
	benutzt := ""
	for _, c := range radAlphabet {
		if r.benutzt[c] && r.status != "fertig" {
			benutzt += string(c)
		}
	}
	now := time.Now()
	if g.paused {
		now = g.pausedAt
	}
	felder := radFelder
	wurf := []M{}
	if r.start() {
		felder = make([]int, radStartFelder)
		for i := range felder {
			felder[i] = i + 1
		}
		ids := append([]int{}, r.reihe...)
		sort.SliceStable(ids, func(a, b int) bool {
			if x, y := len(r.wurf[ids[a]]) > 0, len(r.wurf[ids[b]]) > 0; x != y {
				return x
			}
			return r.mehr(ids[a], ids[b]) > 0
		})
		for _, id := range ids {
			if g.byID(id) != nil {
				wurf = append(wurf, M{"id": id, "w": r.wurf[id]})
			}
		}
	}
	return M{"start": r.start(), "wurf": wurf, "brett": b, "kat": r.kat, "am": r.wer(), "name": g.radName(), "status": r.status, "feld": r.feld, "felder": felder,
		"drehNr": r.drehNr, "bis": max(0, r.bis.Sub(now).Milliseconds()), "text": r.text, "benutzt": benutzt}
}

func (g *Game) radRoute(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Token, Art, Text string
		Step             int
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
	if g.phase != "rad" || in.Step != g.step || g.paused {
		fehler(w, 409, "Das geht gerade nicht.")
		return
	}
	if e := g.radZug(p.ID, in.Art, in.Text); e != "" {
		fehler(w, 409, e)
		return
	}
	antwort(w, M{"ok": true})
}
