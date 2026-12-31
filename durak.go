package main

import (
	"fmt"
	mrand "math/rand"
	"net/http"
	"sort"
	"strings"
	"time"
)

// Durak mit 36 Karten: eigene Karten auf dem Handy, Tisch auf dem Fernseher.
// Karte = Farbe*9 + Wert, Wert 0 = Sechs … 8 = Ass.

const (
	dkPlaetze = 6 // 36 Karten reichen für sechs Leute mit je sechs Karten
	dkZeit    = 50 * time.Second
	dkNach    = 15 * time.Second // Zeit zum Nachlegen
)

type dkPaar struct{ a, d int } // Angriff und Abwehr, d = -1 heißt offen

type Durak struct {
	partien, partie int
	gespielt        map[int]int
	punkte          map[int]int
	verlierer       []string
	sitz            []int
	hand            map[int][]int
	stapel          []int
	trumpf          int // die offene Trumpfkarte
	ablage          int
	tisch           []dkPaar
	an, ab          int // Plätze: Angriff und Abwehr
	abStart         int // so viele Karten hatte die Abwehr am Anfang
	status          string
	bis             time.Time
	text            string
	fertig          map[int]bool
	v               int // zählt jede Änderung
	raus            []int
	durak           int // Verlierer der Partie, 0 = unentschieden
	weiter          int // Platz, der nach der Pause angreift
}

func dkText(c int) string {
	return []string{"6", "7", "8", "9", "10", "B", "D", "K", "A"}[c%9] + farben[c/9]
}

func (d *Durak) istTrumpf(c int) bool { return c/9 == d.trumpf/9 }

func (d *Durak) schlaegt(c, a int) bool {
	if c/9 == a/9 {
		return c%9 > a%9
	}
	return d.istTrumpf(c)
}

func (d *Durak) id(platz int) int { return d.sitz[platz] }

func (d *Durak) hat(id, c int) bool {
	for _, x := range d.hand[id] {
		if x == c {
			return true
		}
	}
	return false
}

func (d *Durak) nimmAus(id, c int) {
	var neu []int
	for _, x := range d.hand[id] {
		if x != c {
			neu = append(neu, x)
		}
	}
	d.hand[id] = neu
}

// naechster Platz mit Karten auf der Hand
func (d *Durak) naechster(platz int) int {
	for i := 1; i <= len(d.sitz); i++ {
		if j := (platz + i) % len(d.sitz); len(d.hand[d.sitz[j]]) > 0 {
			return j
		}
	}
	return platz
}

func (d *Durak) mitKarten() int {
	n := 0
	for _, id := range d.sitz {
		if len(d.hand[id]) > 0 {
			n++
		}
	}
	return n
}

func (d *Durak) offene() int {
	n := 0
	for _, p := range d.tisch {
		if p.d < 0 {
			n++
		}
	}
	return n
}

func (d *Durak) wertLiegt(c int) bool {
	for _, p := range d.tisch {
		if p.a%9 == c%9 || p.d >= 0 && p.d%9 == c%9 {
			return true
		}
	}
	return false
}

/* ---------- Ablauf ---------- */

func (g *Game) durakStart() {
	n := len(g.players)
	d := &Durak{gespielt: map[int]int{}, punkte: map[int]int{}, partien: map[bool]int{true: 1, false: 2}[g.set.Per <= 2]}
	if g.set.Per >= 5 {
		d.partien = 3
	}
	d.partien = max(d.partien, (n+dkPlaetze-1)/dkPlaetze) // alle sollen einmal drankommen
	g.durak = d
	g.durakPartie()
}

func (g *Game) durakPartie() {
	d := g.durak
	var l []*Player
	for _, p := range g.liste() {
		if da(p) {
			l = append(l, p)
		}
	}
	if len(l) < 2 {
		l = g.liste()
	}
	if len(l) < 2 {
		g.durakEnde()
		return
	}
	// Wer am seltensten dran war, spielt zuerst.
	mrand.Shuffle(len(l), func(a, b int) { l[a], l[b] = l[b], l[a] })
	sort.SliceStable(l, func(a, b int) bool { return d.gespielt[l[a].ID] < d.gespielt[l[b].ID] })
	if len(l) > dkPlaetze {
		l = l[:dkPlaetze]
	}
	d.partie++
	d.sitz, d.hand, d.raus, d.ablage, d.durak = nil, map[int][]int{}, nil, 0, 0
	d.stapel = mrand.Perm(36)
	d.trumpf = d.stapel[35]
	for _, p := range l {
		d.sitz = append(d.sitz, p.ID)
		d.gespielt[p.ID]++
		d.zieh(p.ID)
	}
	// Der kleinste Trumpf fängt an.
	beste, erster := 99, mrand.Intn(len(d.sitz))
	for i, id := range d.sitz {
		for _, c := range d.hand[id] {
			if d.istTrumpf(c) && c%9 < beste {
				beste, erster = c%9, i
			}
		}
	}
	d.text = fmt.Sprintf("%s fängt an", g.pkName(d.sitz[erster]))
	if beste < 99 {
		d.text = fmt.Sprintf("%s hat den kleinsten Trumpf (%s) und fängt an", g.pkName(d.sitz[erster]), dkText(d.trumpf/9*9+beste))
	}
	g.durakRunde(erster)
}

func (d *Durak) zieh(id int) {
	for len(d.hand[id]) < 6 && len(d.stapel) > 0 {
		d.hand[id] = append(d.hand[id], d.stapel[0])
		d.stapel = d.stapel[1:]
	}
}

func (g *Game) pkName(id int) string {
	if s := g.byID(id); s != nil {
		return s.Name
	}
	return "Jemand"
}

func (g *Game) durakRunde(platz int) {
	d := g.durak
	if len(d.hand[d.id(platz)]) == 0 {
		platz = d.naechster(platz)
	}
	d.an, d.ab = platz, d.naechster(platz)
	d.abStart = len(d.hand[d.id(d.ab)])
	d.tisch, d.fertig = nil, map[int]bool{}
	d.v++
	d.warte("angriff", dkZeit)
}

func (d *Durak) warte(status string, z time.Duration) {
	d.status, d.bis = status, time.Now().Add(z)
}

func (d *Durak) voll() bool { return len(d.tisch) >= min(6, d.abStart) }

// kannLegen: Darf diese Person die Karte als Angriff dazulegen?
func (d *Durak) kannLegen(id, c int) bool {
	if id == d.id(d.ab) || !d.hat(id, c) {
		return false
	}
	switch d.status {
	case "angriff":
		return id == d.id(d.an)
	case "abwehr", "nachlegen", "nimmt":
		return !d.voll() && d.wertLiegt(c)
	}
	return false
}

func (g *Game) kannSchieben(id, c int) bool {
	d := g.durak
	if !g.set.Schieb || d.status != "abwehr" || id != d.id(d.ab) || !d.hat(id, c) || d.offene() != len(d.tisch) || d.tisch[0].a%9 != c%9 {
		return false
	}
	ziel := d.naechster(d.ab)
	return ziel != d.ab && len(d.tisch) < 6 && len(d.hand[d.id(ziel)]) >= len(d.tisch)+1
}

// durakPruefe beendet das Nachlegen, sobald niemand mehr kann oder will.
func (g *Game) durakPruefe() {
	d := g.durak
	if d.status != "nachlegen" && d.status != "nimmt" {
		return
	}
	for _, id := range d.sitz {
		if d.fertig[id] {
			continue
		}
		for _, c := range d.hand[id] {
			if d.kannLegen(id, c) {
				return
			}
		}
	}
	if b := time.Now().Add(1700 * time.Millisecond); b.Before(d.bis) {
		d.bis = b
	}
}

// durakLeer merkt sich, wer ohne Karten ist, sobald der Stapel leer ist.
func (d *Durak) leer() {
	if len(d.stapel) > 0 {
		return
	}
	for i := range d.sitz {
		id := d.sitz[(d.an+i)%len(d.sitz)]
		schon := len(d.hand[id]) > 0
		for _, r := range d.raus {
			schon = schon || r == id
		}
		if !schon {
			d.raus = append(d.raus, id)
		}
	}
}

func (g *Game) durakRundeEnde(genommen bool) {
	d := g.durak
	ab := d.id(d.ab)
	n := 0
	for _, p := range d.tisch {
		k := []int{p.a}
		if p.d >= 0 {
			k = append(k, p.d)
		}
		n += len(k)
		if genommen {
			d.hand[ab] = append(d.hand[ab], k...)
		}
	}
	if genommen {
		d.text = fmt.Sprintf("%s nimmt %d Karten auf", g.pkName(ab), n)
	} else {
		d.ablage += n
		d.text = g.pkName(ab) + " hat alles abgewehrt"
	}
	for i := range d.sitz { // Angriff zieht zuerst, Abwehr zuletzt
		if j := (d.an + i) % len(d.sitz); j != d.ab {
			d.zieh(d.sitz[j])
		}
	}
	d.zieh(ab)
	d.weiter = d.ab
	if genommen {
		d.weiter = (d.ab + 1) % len(d.sitz)
	}
	d.leer()
	d.tisch = nil
	d.v++
	d.warte("pause", 2200*time.Millisecond)
	if d.mitKarten() < 2 {
		g.durakPartieEnde()
	}
}

func (g *Game) durakPartieEnde() {
	d := g.durak
	d.durak = 0
	for _, id := range d.sitz {
		if len(d.hand[id]) > 0 {
			d.durak = id
		}
	}
	n := len(d.raus)
	for i, id := range d.raus {
		if d.durak == 0 {
			d.punkte[id] += 1000 - 800*i/max(1, n)
		} else {
			d.punkte[id] += 1000 * (n - i) / n
		}
	}
	if d.durak != 0 {
		d.text = g.pkName(d.durak) + " ist der Durak!"
		d.verlierer = append(d.verlierer, g.pkName(d.durak))
	} else {
		d.text = "Unentschieden, niemand ist der Durak"
	}
	d.tisch = nil
	d.v++
	d.warte("ende", 12*time.Second)
}

func (g *Game) durakNaechste() {
	if g.durak.partie >= g.durak.partien {
		g.durakEnde()
	} else {
		g.durakPartie()
	}
}

func (g *Game) durakEnde() {
	g.werte()
	g.verbuche()
	z := time.Duration(0)
	if g.set.Auto {
		z = 12 * time.Second
	}
	g.wechsel("reveal", z)
}

func (g *Game) durakTick() {
	d := g.durak
	for i, id := range d.sitz {
		if g.byID(id) == nil && (len(d.hand[id]) > 0 || !d.war(id)) {
			g.durakWeg(i)
			return
		}
	}
	if d.status == "angriff" || d.status == "abwehr" {
		p := g.byID(d.id(map[bool]int{true: d.an, false: d.ab}[d.status == "angriff"]))
		if p != nil && !da(p) && time.Until(d.bis) > 10*time.Second {
			d.bis = time.Now().Add(10 * time.Second) // Handy ist weg
		}
	}
	if time.Now().Before(d.bis) {
		return
	}
	g.durakZeitUm()
}

func (d *Durak) war(id int) bool {
	for _, r := range d.raus {
		if r == id {
			return true
		}
	}
	return false
}

func (g *Game) durakZeitUm() {
	d := g.durak
	switch d.status {
	case "angriff": // die kleinste Karte, Trümpfe zuletzt
		id := d.id(d.an)
		h := append([]int{}, d.hand[id]...)
		sort.Slice(h, func(a, b int) bool {
			if d.istTrumpf(h[a]) != d.istTrumpf(h[b]) {
				return d.istTrumpf(h[b])
			}
			return h[a]%9 < h[b]%9
		})
		g.durakZug(id, "legen", dkText(h[0]), 0)
	case "abwehr":
		g.durakZug(d.id(d.ab), "nehmen", "", 0)
	case "nachlegen":
		g.durakRundeEnde(false)
	case "nimmt":
		g.durakRundeEnde(true)
	case "pause":
		g.durakRunde(d.weiter)
	case "ende":
		if g.set.Auto {
			g.durakNaechste()
		}
	}
}

// durakWeg nimmt eine entfernte Person vom Tisch, ihre Karten kommen auf die Ablage.
func (g *Game) durakWeg(platz int) {
	d := g.durak
	id := d.sitz[platz]
	d.ablage += len(d.hand[id])
	var neu []int
	for _, x := range d.raus {
		if x != id {
			neu = append(neu, x)
		}
	}
	d.raus = neu
	beteiligt := d.status != "pause" && d.status != "ende" && (platz == d.an || platz == d.ab)
	setz := func(p int) int {
		if p > platz {
			return p - 1
		}
		return p
	}
	d.sitz = append(append([]int{}, d.sitz[:platz]...), d.sitz[platz+1:]...)
	delete(d.hand, id)
	d.an, d.ab, d.weiter = setz(d.an), setz(d.ab), setz(d.weiter)
	d.v++
	if len(d.sitz) == 0 {
		g.durakEnde()
		return
	}
	d.an, d.ab, d.weiter = d.an%len(d.sitz), d.ab%len(d.sitz), d.weiter%len(d.sitz)
	if d.status == "ende" {
		return
	}
	if beteiligt || len(d.sitz) < 2 {
		for _, p := range d.tisch {
			d.ablage++
			if p.d >= 0 {
				d.ablage++
			}
		}
		d.tisch = nil
		for i := range d.sitz {
			d.zieh(d.sitz[(d.an+i)%len(d.sitz)])
		}
		d.leer()
		d.weiter, d.text = d.an, "Die Runde beginnt neu"
		d.warte("pause", 1500*time.Millisecond)
	}
	if d.tisch == nil && d.mitKarten() < 2 {
		if d.leer(); len(d.raus) > 0 || d.mitKarten() == 0 {
			g.durakPartieEnde()
		} else { // nur noch eine Person am Tisch
			d.hand = map[int][]int{}
			d.stapel = nil
			d.leer()
			g.durakPartieEnde()
		}
		return
	}
	g.durakPruefe()
}

func (g *Game) durakZug(id int, art, karte string, ziel int) string {
	d := g.durak
	c := -1
	for _, x := range d.hand[id] {
		if dkText(x) == karte {
			c = x
		}
	}
	name := g.pkName(id)
	spaet := "Das geht gerade nicht mehr."
	switch art {
	case "legen":
		if c < 0 || !d.kannLegen(id, c) {
			return spaet
		}
		d.nimmAus(id, c)
		d.tisch = append(d.tisch, dkPaar{c, -1})
		delete(d.fertig, id)
		switch d.status {
		case "angriff":
			d.text = name + " greift mit " + karte + " an"
			d.warte("abwehr", dkZeit)
		case "nimmt":
			d.text = name + " legt " + karte + " noch dazu"
			d.bis = time.Now().Add(dkNach)
		case "abwehr":
			d.text = name + " legt " + karte + " nach"
			if time.Until(d.bis) < 25*time.Second {
				d.bis = time.Now().Add(25 * time.Second)
			}
		default:
			d.text = name + " legt " + karte + " nach"
			d.warte("abwehr", dkZeit)
		}
	case "schlagen":
		if d.status != "abwehr" || id != d.id(d.ab) || c < 0 || ziel < 0 || ziel >= len(d.tisch) || d.tisch[ziel].d >= 0 {
			return spaet
		}
		if !d.schlaegt(c, d.tisch[ziel].a) {
			return karte + " schlägt " + dkText(d.tisch[ziel].a) + " nicht."
		}
		d.nimmAus(id, c)
		d.tisch[ziel].d = c
		d.fertig = map[int]bool{} // neue Werte auf dem Tisch
		d.text = fmt.Sprintf("%s schlägt %s mit %s", name, dkText(d.tisch[ziel].a), karte)
		if d.offene() == 0 {
			d.warte("nachlegen", dkNach)
		} else {
			d.warte("abwehr", dkZeit)
		}
	case "schieben":
		if c < 0 || !g.kannSchieben(id, c) {
			return spaet
		}
		d.nimmAus(id, c)
		d.tisch = append(d.tisch, dkPaar{c, -1})
		neu := d.naechster(d.ab)
		d.an, d.ab = d.ab, neu
		d.abStart = len(d.hand[d.id(neu)])
		d.fertig = map[int]bool{}
		d.text = fmt.Sprintf("%s schiebt mit %s weiter zu %s!", name, karte, g.pkName(d.id(neu)))
		d.warte("abwehr", dkZeit)
	case "nehmen":
		if d.status != "abwehr" || id != d.id(d.ab) {
			return spaet
		}
		d.fertig = map[int]bool{}
		d.text = name + " nimmt. Wer legt noch etwas dazu?"
		d.warte("nimmt", dkNach)
	case "fertig":
		if d.status != "nachlegen" && d.status != "nimmt" || id == d.id(d.ab) {
			return ""
		}
		if ziel != d.v { // inzwischen liegt etwas Neues
			return ""
		}
		d.fertig[id] = true
		g.durakPruefe()
		return ""
	default:
		return spaet
	}
	d.v++
	d.leer()
	g.durakPruefe()
	return ""
}

/* ---------- Ansichten ---------- */

func (g *Game) durakInfo() M {
	d := g.durak
	now := time.Now()
	if g.paused {
		now = g.pausedAt
	}
	tisch := [][]string{}
	for _, p := range d.tisch {
		x := []string{dkText(p.a)}
		if p.d >= 0 {
			x = append(x, dkText(p.d))
		}
		tisch = append(tisch, x)
	}
	sitze := []M{}
	spielt := d.status != "pause" && d.status != "ende"
	for i, id := range d.sitz {
		rolle := ""
		if spielt && i == d.an {
			rolle = "an"
		} else if spielt && i == d.ab {
			rolle = "ab"
		}
		platz := 0
		for j, r := range d.raus {
			if r == id {
				platz = j + 1
			}
		}
		sitze = append(sitze, M{"id": id, "n": len(d.hand[id]), "rolle": rolle, "platz": platz, "durak": d.status == "ende" && d.durak == id,
			"fertig": d.fertig[id] && (d.status == "nachlegen" || d.status == "nimmt")})
	}
	wer := ""
	switch d.status {
	case "angriff":
		wer = g.pkName(d.id(d.an)) + " greift " + g.pkName(d.id(d.ab)) + " an"
	case "abwehr":
		wer = g.pkName(d.id(d.ab)) + " muss abwehren"
	case "nachlegen":
		wer = "Legt noch jemand nach?"
	case "nimmt":
		wer = g.pkName(d.id(d.ab)) + " nimmt gleich auf"
	}
	knopf := "Nächste Partie"
	if d.partie >= d.partien {
		knopf = "Zur Auswertung"
	}
	return M{"status": d.status, "partie": d.partie, "von": d.partien, "stapel": len(d.stapel), "trumpf": dkText(d.trumpf), "farbe": farben[d.trumpf/9],
		"tisch": tisch, "sitze": sitze, "text": d.text, "wer": wer, "bis": max(0, d.bis.Sub(now).Milliseconds()), "schieb": g.set.Schieb,
		"knopf": knopf, "v": d.v, "durak": map[bool]string{true: g.pkName(d.durak)}[d.durak != 0], "verlierer": strings.Join(d.verlierer, ", ")}
}

// durakMein: nur fürs eigene Handy.
func (g *Game) durakMein(id int) M {
	d := g.durak
	platz := -1
	for i, x := range d.sitz {
		if x == id {
			platz = i
		}
	}
	if platz < 0 {
		return M{"zuschauer": true}
	}
	h := append([]int{}, d.hand[id]...)
	sort.Slice(h, func(a, b int) bool {
		if d.istTrumpf(h[a]) != d.istTrumpf(h[b]) {
			return d.istTrumpf(h[b])
		}
		if h[a]/9 != h[b]/9 {
			return h[a]/9 < h[b]/9
		}
		return h[a]%9 < h[b]%9
	})
	karten := []M{}
	kann := false
	for _, c := range h {
		x := M{"k": dkText(c), "t": d.istTrumpf(c), "legen": d.kannLegen(id, c), "schieb": g.kannSchieben(id, c)}
		ziele := []int{}
		if d.status == "abwehr" && platz == d.ab {
			for i, p := range d.tisch {
				if p.d < 0 && d.schlaegt(c, p.a) {
					ziele = append(ziele, i)
				}
			}
		}
		x["ziele"] = ziele
		kann = kann || x["legen"].(bool)
		karten = append(karten, x)
	}
	rolle := "mit"
	switch {
	case d.status == "pause" || d.status == "ende":
		rolle = "warten"
	case len(h) == 0 && d.war(id):
		rolle = "raus"
	case platz == d.ab:
		rolle = "ab"
	case platz == d.an:
		rolle = "an"
	}
	return M{"karten": karten, "rolle": rolle, "fertig": d.fertig[id], "kann": kann, "durak": d.status == "ende" && d.durak == id, "raus": d.war(id)}
}

func (g *Game) durakRoute(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Token, Art, Karte string
		Step, Ziel        int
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
	if g.phase != "durak" || in.Step != g.step || g.paused {
		fehler(w, 409, "Das geht gerade nicht.")
		return
	}
	sitzt := false
	for _, id := range g.durak.sitz {
		sitzt = sitzt || id == p.ID
	}
	if !sitzt {
		fehler(w, 409, "Du bist in der nächsten Partie dabei.")
		return
	}
	if e := g.durakZug(p.ID, in.Art, in.Karte, in.Ziel); e != "" {
		fehler(w, 409, e)
		return
	}
	antwort(w, M{"ok": true})
}
