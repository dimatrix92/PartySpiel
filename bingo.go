package main

import (
	"fmt"
	mrand "math/rand"
	"net/http"
	"time"
)

// Bingo mit 75 Zahlen: Jeder hat eine eigene Karte auf dem Handy, der Fernseher zieht.

type Bingo struct {
	topf    []int
	gezogen []int
	war     map[int]bool
	karte   map[int][25]int // Spalte für Spalte B-I-N-G-O, Feld 12 ist frei (0)
	kreuz   map[int]map[int]bool
	sperre  map[int]time.Time // nach einem Fehlalarm kurz gesperrt
	sieger  []int
	plaetze int
	status  string // zieht, jubel, schluss, ende
	bis     time.Time
	text    string
	v       int
}

func (g *Game) bingoStart() {
	n := len(g.players)
	b := &Bingo{topf: mrand.Perm(75), war: map[int]bool{}, karte: map[int][25]int{}, kreuz: map[int]map[int]bool{}, sperre: map[int]time.Time{},
		plaetze: 3, status: "zieht", bis: time.Now().Add(5 * time.Second), text: "Karten sind verteilt, gleich geht’s los!"}
	if n <= 2 {
		b.plaetze = 1
	} else if n <= 4 {
		b.plaetze = 2
	}
	g.bingo = b
	for _, p := range g.liste() {
		b.gib(p.ID)
	}
}

// gib teilt eine Karte aus, auch an Leute, die später dazukommen.
func (b *Bingo) gib(id int) {
	if _, ok := b.karte[id]; ok {
		return
	}
	var k [25]int
	for s := 0; s < 5; s++ {
		z := mrand.Perm(15)
		for r := 0; r < 5; r++ {
			k[s*5+r] = s*15 + z[r] + 1
		}
	}
	k[12] = 0
	b.karte[id], b.kreuz[id] = k, map[int]bool{0: true}
}

var bgReihen = func() [][5]int {
	var l [][5]int
	var a, c [5]int
	for i := 0; i < 5; i++ {
		var s, r [5]int
		for j := 0; j < 5; j++ {
			s[j], r[j] = i*5+j, j*5+i
		}
		l = append(l, s, r)
		a[i], c[i] = i*6, i*4+4
	}
	return append(l, a, c)
}()

// fehlt zählt, wie viele Felder zur besten Reihe noch fehlen.
func bgFehlt(k [25]int, hat map[int]bool) (int, [5]int) {
	best, welche := 9, bgReihen[0]
	for _, r := range bgReihen {
		n := 0
		for _, f := range r {
			if k[f] != 0 && !hat[k[f]] {
				n++
			}
		}
		if n < best {
			best, welche = n, r
		}
	}
	return best, welche
}

func bgName(z int) string { return string("BINGO"[(z-1)/15]) + fmt.Sprint(z) }

func (g *Game) bingoZieh() {
	b := g.bingo
	if len(b.topf) == 0 {
		if b.status != "schluss" {
			b.status, b.bis, b.text = "schluss", time.Now().Add(20*time.Second), "Alle Zahlen sind gezogen. Letzte Chance!"
			b.v++
			return
		}
		g.bingoEnde()
		return
	}
	z := b.topf[0] + 1
	b.topf = b.topf[1:]
	b.gezogen = append(b.gezogen, z)
	b.war[z] = true
	b.status, b.bis, b.text = "zieht", time.Now().Add(time.Duration(g.set.Takt*float64(time.Second))), ""
	b.v++
}

func (g *Game) bingoEnde() {
	g.werte()
	g.verbuche()
	z := time.Duration(0)
	if g.set.Auto {
		z = 11 * time.Second
	}
	g.wechsel("reveal", z)
}

func (b *Bingo) punkte(i int) int { return []int{1000, 700, 500}[min(i, 2)] }

// bingoWeiter: „Weiter“ der Spielleitung zieht die nächste Zahl.
func (g *Game) bingoWeiter() {
	if g.bingo.status == "ende" {
		g.bingoEnde()
	} else {
		g.bingoZieh()
	}
}

func (g *Game) bingoTick() {
	b := g.bingo
	if time.Now().Before(b.bis) {
		return
	}
	switch b.status {
	case "ende":
		g.bingoEnde()
	case "jubel":
		b.status, b.text = "zieht", "Weiter geht’s, es sind noch Plätze frei!"
		b.v++
		b.bis = time.Now().Add(2 * time.Second)
	default:
		if g.set.Auto || b.status == "schluss" {
			g.bingoZieh()
		}
	}
}

func (g *Game) bingoZug(id int, art string, n int) string {
	b := g.bingo
	b.gib(id)
	switch art {
	case "kreuz":
		if !b.war[n] {
			return "Diese Zahl wurde noch nicht gezogen."
		}
		for _, z := range b.karte[id] {
			if z == n {
				b.kreuz[id][n] = true
				return ""
			}
		}
		return "Diese Zahl steht nicht auf deiner Karte."
	case "bingo":
		for _, s := range b.sieger {
			if s == id {
				return "Du hattest schon Bingo."
			}
		}
		if b.status == "ende" {
			return "Zu spät, alle Plätze sind weg."
		}
		if time.Now().Before(b.sperre[id]) {
			return "Nach dem Fehlalarm musst du kurz warten."
		}
		if n, _ := bgFehlt(b.karte[id], b.kreuz[id]); n > 0 {
			b.sperre[id] = time.Now().Add(10 * time.Second)
			b.text = "Fehlalarm bei " + g.pkName(id) + "!"
			b.v++
			if n == 1 {
				return "Noch kein Bingo: Dir fehlt noch ein Kreuz."
			}
			return fmt.Sprintf("Noch kein Bingo: Dir fehlen noch %d Kreuze.", n)
		}
		b.sieger = append(b.sieger, id)
		b.text = "BINGO! " + g.pkName(id)
		b.status, b.bis = "jubel", time.Now().Add(5*time.Second)
		offen := 0
		for x := range b.karte {
			if g.byID(x) != nil {
				offen++
			}
		}
		if len(b.sieger) >= b.plaetze || len(b.sieger) >= offen {
			b.status, b.bis = "ende", time.Now().Add(6*time.Second)
		}
		b.v++
		return ""
	}
	return "Das geht gerade nicht."
}

func (g *Game) bingoInfo() M {
	b := g.bingo
	nah := 0
	sieger := map[int]bool{}
	namen := []M{}
	for i, id := range b.sieger {
		sieger[id] = true
		if p := g.byID(id); p != nil {
			namen = append(namen, M{"name": p.Name, "emoji": p.Emoji, "punkte": b.punkte(i)})
		}
	}
	for id, k := range b.karte {
		if n, _ := bgFehlt(k, b.war); n <= 1 && !sieger[id] && g.byID(id) != nil {
			nah++
		}
	}
	gez := append([]int{}, b.gezogen...)
	name := ""
	if len(gez) > 0 {
		name = bgName(gez[len(gez)-1])
	}
	return M{"gezogen": gez, "name": name, "status": b.status, "text": b.text, "sieger": namen, "plaetze": b.plaetze, "nah": nah, "v": b.v, "auto": g.set.Auto}
}

func (g *Game) bingoMein(id int) M {
	b := g.bingo
	b.gib(id)
	k := b.karte[id]
	kreuz := []int{}
	for _, z := range k {
		if b.kreuz[id][z] {
			kreuz = append(kreuz, z)
		}
	}
	platz := 0
	for i, s := range b.sieger {
		if s == id {
			platz = i + 1
		}
	}
	m := M{"karte": k, "kreuz": kreuz, "platz": platz}
	if platz > 0 {
		_, m["reihe"] = bgFehlt(k, b.kreuz[id])
	}
	return m
}

func (g *Game) bingoRoute(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Token, Art string
		Step, N    int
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
	if g.phase != "bingo" || in.Step != g.step { // in der Pause darf weiter gesucht und angekreuzt werden
		fehler(w, 409, "Das geht gerade nicht.")
		return
	}
	if e := g.bingoZug(p.ID, in.Art, in.N); e != "" {
		fehler(w, 409, e)
		return
	}
	antwort(w, M{"ok": true})
}
