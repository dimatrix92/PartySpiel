// Partyspiel: kleiner Spielserver fürs WLAN. Fernseher = /tv, Handys = /
package main

import (
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"io/fs"
	"math"
	mrand "math/rand"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

//go:embed web fragen.json
var eingebaut embed.FS

type Melodie struct {
	Titel string  `json:"titel"`
	Tempo float64 `json:"tempo"`
	Noten string  `json:"noten"`
}
type Fragen struct {
	Quiz       [][]string `json:"quiz"`
	Schaetzen  [][]any    `json:"schaetzen"`
	WahrFalsch [][]any    `json:"wahrfalsch"`
	Emoji      [][]string `json:"emoji"`
	WerWuerde  []string   `json:"werwuerde"`
	Wolke      []string   `json:"wolke"`
	Songs      [][]string `json:"songs"`      // Interpret, Titel: spielt der DJ selbst ab
	Gluecksrad [][]string `json:"gluecksrad"` // Kategorie, Lösung
	Groessen   [][]any    `json:"groessen"`   // Bild, Name, Länge, Bild, Name, Länge
	Melodien   []Melodie  `json:"melodien"`
}

type Player struct {
	ID    int
	Name  string
	Emoji string
	Score int
	Delta int
	Seen  time.Time
	Host  bool
}
type Item struct {
	Game    string
	First   bool // erste Aufgabe eines Blocks -> Einleitung davor
	Last    bool // letzte Aufgabe eines Blocks -> Zwischenstand danach
	Q       string
	Opts    []string
	OptIDs  []int
	Correct int
	Value   float64
	Unit    string
	Info    string
	Noten   string
	Tempo   float64
	Datei   string
	Song    string // nur DJ-Runden
	Art     string // Augenmaß: winkel, strecke, flaeche, groesse, zeit, stadt, farbe, menge
	A, B    string // Augenmaß: Bilder beim Größenvergleich, Stadt oder Zählbild
	Stufe   int    // Quiz: Schwierigkeit 1 bis 5
	Dur     time.Duration
}
type Answer struct {
	V    float64
	X, Y float64 // Augenmaß: Tipp auf der Karte
	T    time.Time
}
type Abend struct {
	Name   string `json:"name"`
	Emoji  string `json:"emoji"`
	Spiele int    `json:"spiele"` // gewonnene Einzelspiele
	Runden int    `json:"runden"` // gewonnene Gesamtrunden
	Punkte int    `json:"punkte"`
}

func (g *Game) konto(p *Player) *Abend {
	k := strings.ToLower(p.Name)
	a := g.abend[k]
	if a == nil {
		a = &Abend{}
		g.abend[k] = a
	}
	a.Name, a.Emoji = p.Name, p.Emoji
	return a
}

func (g *Game) rangliste() []*Abend {
	l := []*Abend{}
	for _, a := range g.abend {
		l = append(l, a)
	}
	sort.Slice(l, func(i, j int) bool {
		if l[i].Spiele != l[j].Spiele {
			return l[i].Spiele > l[j].Spiele
		}
		if l[i].Punkte != l[j].Punkte {
			return l[i].Punkte > l[j].Punkte
		}
		return l[i].Name < l[j].Name
	})
	return l
}

// verbuche schreibt nach jeder Aufgabe Punkte und nach jedem Spiel den Sieg gut.
func (g *Game) verbuche() {
	best := 0
	for _, p := range g.players {
		if p.Delta > 0 {
			g.konto(p).Punkte += p.Delta
		}
		best = max(best, p.Score-g.vorher[p.ID])
	}
	if !g.items[g.idx].Last || best == 0 {
		return
	}
	for _, p := range g.players {
		if p.Score-g.vorher[p.ID] == best {
			g.konto(p).Spiele++
		}
	}
}

func (g *Game) rundensieg() {
	best := 0
	for _, p := range g.players {
		best = max(best, p.Score)
	}
	for _, p := range g.players {
		if best > 0 && p.Score == best {
			g.konto(p).Runden++
		}
	}
}

// Voreinstellung und Höchstwert der Runden je Spiel
var rundenStd = map[string][2]int{"mio": {1, 5}, "quiz": {3, 30}, "schaetzen": {3, 25}, "musik": {3, 20}, "wahrfalsch": {3, 24}, "emoji": {3, 20}, "reaktion": {2, 20}, "tippen": {1, 10},
	"werwuerde": {3, 24}, "pferde": {1, 10}, "wolke": {1, 10}, "mass": {3, 20}, "rad": {1, 10}, "bingo": {1, 10}, "poker": {6, 50}, "durak": {2, 10}}

func (g *Game) runden(spiel string) int {
	r := rundenStd[spiel]
	if n := g.set.Runden[spiel]; n > 0 {
		return min(n, r[1])
	}
	return r[0]
}

func rundenPruef(m map[string]int) map[string]int {
	o := map[string]int{}
	for k, r := range rundenStd {
		o[k] = r[0]
		if n := m[k]; n > 0 {
			o[k] = min(n, r[1])
		}
	}
	return o
}

type Settings struct {
	Games  []string       `json:"games"`
	Runden map[string]int `json:"runden"` // wie oft jedes Spiel gespielt wird
	Einzel string         `json:"einzel"` // nur dieses Spiel, leer = gemischte Runde
	Takt   float64        `json:"takt"`   // Bingo: Sekunden pro Zahl
	Stumm  bool           `json:"stumm"`  // Fernseher ohne Ton
	Auto   bool           `json:"auto"`
	DJ     bool           `json:"dj"`
	Hand   bool           `json:"hand"`   // Pferderennen: Karten einzeln aufdecken
	Chips  bool           `json:"chips"`  // Pferderennen: mit Chips setzen, erhöhen, aussteigen
	Offen  bool           `json:"offen"`  // Pferderennen: zeigen, wer auf welche Farbe gesetzt hat
	Wolke  []string       `json:"wolke"`  // eigene Umfragen, haben Vorrang
	Schieb bool           `json:"schieb"` // Durak: Weiterschieben erlaubt
	Thema  string         `json:"thema"`  // Aussehen: casino, neon, geburtstag, silvester
	Team   bool           `json:"team"`   // Millionen-Quiz: Zweierteams
}

var alleSpiele = []string{"quiz", "schaetzen", "musik", "wahrfalsch", "emoji", "reaktion", "tippen", "werwuerde", "pferde", "wolke", "mass", "rad", "mio", "bingo", "poker", "durak"}

var themen = []string{"casino", "neon", "geburtstag", "silvester"}

type Game struct {
	mu       sync.Mutex
	key      string
	players  map[string]*Player // Token -> Spieler
	nextID   int
	phase    string // lobby intro play (race) reveal board final
	texte    map[int][]string
	rennen   []Zug
	zugNr    int // aufgedeckte Karten, wenn von Hand aufgedeckt wird
	zugAb    time.Time
	einsatz  map[int]int // Chips im Pferderennen
	raus     map[int]bool
	rad      *Rad
	radFolge []int // Reihenfolge beim Glücksrad, gilt für alle Rätsel einer Runde
	radErst  int
	mio      *Mio
	tvCodes  map[string]*tvCode // Fernseher, die auf die Freigabe per Handy warten
	abendWeg bool               // Rangliste wurde bewusst gelöscht
	poker    *Poker
	durak    *Durak
	bingo    *Bingo
	mord     *Mord
	abend    map[string]*Abend // Rangliste des Abends, Schlüssel ist der Name
	vorher   map[int]int       // Punktestand vor dem laufenden Spiel
	step     int
	items    []Item
	idx      int
	answers  map[int]Answer
	begin    time.Time
	end      time.Time
	goAt     time.Time
	paused   bool
	pausedAt time.Time
	set      Settings
	used     map[string]int // schon gespielt, je größer desto später
	usedN    int
	problem  string
	dir      string
	port     int
	pin      string // nur in der Cloud: schaltet Fernseher und Spielleitung frei
	extern   string // öffentliche Adresse in der Cloud
	fehl     int
	fehlAb   time.Time
}

func (g *Game) hatDJ() bool {
	for _, p := range g.players {
		if p.Host {
			return true
		}
	}
	return false
}

func (g *Game) ladeFragen() Fragen {
	var f Fragen
	g.problem = ""
	if b, err := os.ReadFile(filepath.Join(g.dir, "fragen.json")); err == nil {
		b = []byte(strings.TrimPrefix(string(b), "\ufeff"))
		if err = json.Unmarshal(b, &f); err == nil {
			return f
		}
		g.problem = "fragen.json hat einen Fehler, die eingebauten Fragen werden benutzt: " + err.Error()
		f = Fragen{}
	}
	b, _ := eingebaut.ReadFile("fragen.json")
	json.Unmarshal(b, &f)
	return f
}

func (g *Game) eigeneMusik() []string {
	var out []string
	es, _ := os.ReadDir(filepath.Join(g.dir, "musik"))
	for _, e := range es {
		switch strings.ToLower(filepath.Ext(e.Name())) {
		case ".mp3", ".m4a", ".ogg", ".wav":
			out = append(out, e.Name())
		}
	}
	return out
}

func titel(datei string) string { return strings.TrimSuffix(datei, filepath.Ext(datei)) }

// merkwort: kurzer Schlüssel für das Gedächtnis
func merkwort(art, s string) string {
	h := fnv.New32a()
	h.Write([]byte(art + "|" + s))
	return strconv.FormatUint(uint64(h.Sum32()), 36)
}

// waehle nimmt n Einträge: zuerst noch nie gespielte, danach die am längsten zurückliegenden.
func (g *Game) waehle(art string, namen []string, n int) []int {
	l := mrand.Perm(len(namen))
	sort.SliceStable(l, func(a, b int) bool {
		return g.used[merkwort(art, namen[l[a]])] < g.used[merkwort(art, namen[l[b]])]
	})
	l = l[:min(n, len(l))]
	mrand.Shuffle(len(l), func(a, b int) { l[a], l[b] = l[b], l[a] })
	for _, i := range l {
		g.usedN++
		g.used[merkwort(art, namen[i])] = g.usedN
	}
	return l
}

// gedaechtnis liefert alles Gespielte, das Älteste zuerst. Der Fernseher hebt es auf.
func (g *Game) gedaechtnis() string {
	l := make([]string, 0, len(g.used))
	for k := range g.used {
		l = append(l, k)
	}
	sort.Slice(l, func(a, b int) bool { return g.used[l[a]] < g.used[l[b]] })
	if len(l) > 4000 {
		l = l[len(l)-4000:]
	}
	return strings.Join(l, " ")
}

func (g *Game) erinnere(t string) {
	alt := strings.Fields(t)
	if len(alt) > 4000 || len(alt) == 0 {
		return
	}
	neu := strings.Fields(g.gedaechtnis())
	g.used, g.usedN = map[string]int{}, 0
	for _, k := range append(alt, neu...) {
		if len(k) <= 8 {
			g.usedN++
			g.used[k] = g.usedN
		}
	}
}

type Quizfrage struct {
	Q     string
	A     []string // richtige Antwort zuerst
	Stufe int
}

// quizfragen trennt die Schwierigkeit ab: sechster Eintrag „1“ bis „5“.
func quizfragen(roh [][]string) []Quizfrage {
	var out []Quizfrage
	for _, q := range roh {
		f := Quizfrage{}
		if n := len(q); n == 6 && len(q[5]) == 1 && q[5] >= "1" && q[5] <= "5" {
			f.Stufe = int(q[5][0] - '0')
			q = q[:5]
		}
		if len(q) >= 3 {
			f.Q, f.A = q[0], q[1:]
			out = append(out, f)
		}
	}
	return out
}

// quizwahl sucht zu jeder gewünschten Stufe eine Frage aus.
func (g *Game) quizwahl(alle []Quizfrage, stufen []int) []Quizfrage {
	var out []Quizfrage
	for _, st := range stufen {
		var src []Quizfrage
		for _, q := range alle {
			if q.Stufe == st {
				src = append(src, q)
			}
		}
		if len(src) == 0 {
			src = alle
		}
		namen := make([]string, len(src))
		for i, q := range src {
			namen[i] = q.Q
		}
		for _, i := range g.waehle("quiz", namen, 1) {
			out = append(out, src[i])
		}
	}
	return out
}

func mische(richtig string, falsch []string) ([]string, int) {
	o := append([]string{richtig}, falsch...)
	p := mrand.Perm(len(o))
	r, c := make([]string, len(o)), 0
	for i, j := range p {
		r[i] = o[j]
		if j == 0 {
			c = i
		}
	}
	return r, c
}

func andere(namen []string, ausser, n int) []string {
	var r []string
	for _, i := range mrand.Perm(len(namen)) {
		if i != ausser && namen[i] != namen[ausser] && len(r) < n {
			r = append(r, namen[i])
		}
	}
	return r
}

func (g *Game) baue() []Item {
	f := g.ladeFragen()
	var out []Item
	order := append([]string{}, g.set.Games...)
	if g.set.Einzel != "" {
		order = []string{g.set.Einzel}
	}
	mrand.Shuffle(len(order), func(a, b int) { order[a], order[b] = order[b], order[a] })
	for _, s := range order {
		var bl []Item
		n := g.runden(s)
		if s == "musik" && g.set.Stumm && !(g.set.DJ && g.hatDJ()) {
			continue // ohne Ton nicht lösbar
		}
		switch s {
		case "quiz": // wird von Frage zu Frage schwerer
			stufen, hoch := make([]int, n), 3.0
			if n >= 5 {
				hoch = 4
			}
			for i := range stufen {
				stufen[i] = 1 + int(math.Round(float64(i)*hoch/float64(max(1, n-1))))
			}
			if n == 1 {
				stufen[0] = 1 + mrand.Intn(4)
			}
			for _, q := range g.quizwahl(quizfragen(f.Quiz), stufen) {
				o, c := mische(q.A[0], q.A[1:])
				bl = append(bl, Item{Q: q.Q, Opts: o, Correct: c, Stufe: q.Stufe, Dur: 20 * time.Second})
			}
		case "mio":
			if len(quizfragen(f.Quiz)) < 15 {
				continue
			}
			for i := 0; i < n; i++ {
				bl = append(bl, Item{Q: "Millionen-Quiz"})
			}
		case "emoji":
			var src [][]string
			for _, q := range f.Emoji {
				if len(q) >= 3 {
					src = append(src, q)
				}
			}
			namen := make([]string, len(src))
			for i, q := range src {
				namen[i] = q[0]
			}
			for _, i := range g.waehle(s, namen, n) {
				o, c := mische(src[i][1], src[i][2:])
				bl = append(bl, Item{Q: src[i][0], Opts: o, Correct: c, Dur: 20 * time.Second})
			}
		case "schaetzen":
			var namen []string
			var its []Item
			for _, q := range f.Schaetzen {
				if len(q) < 2 {
					continue
				}
				t, a := q[0].(string)
				v, b := q[1].(float64)
				if !a || !b {
					continue
				}
				u := ""
				if len(q) > 2 {
					u, _ = q[2].(string)
				}
				namen = append(namen, t)
				its = append(its, Item{Q: t, Value: v, Unit: u, Dur: 30 * time.Second})
			}
			for _, i := range g.waehle(s, namen, n) {
				bl = append(bl, its[i])
			}
		case "wahrfalsch":
			var namen []string
			var its []Item
			for _, q := range f.WahrFalsch {
				if len(q) < 2 {
					continue
				}
				t, a := q[0].(string)
				v, b := q[1].(bool)
				if !a || !b {
					continue
				}
				c, info := 1, ""
				if v {
					c = 0
				}
				if len(q) > 2 {
					info, _ = q[2].(string)
				}
				namen = append(namen, t)
				its = append(its, Item{Q: t, Opts: []string{"Wahr", "Falsch"}, Correct: c, Info: info, Dur: 14 * time.Second})
			}
			for _, i := range g.waehle(s, namen, n) {
				bl = append(bl, its[i])
			}
		case "musik":
			if g.set.DJ && g.hatDJ() && len(f.Songs) >= 4 {
				var t []string
				for _, x := range f.Songs {
					if len(x) >= 2 {
						t = append(t, x[0]+" – "+x[1])
					}
				}
				for _, i := range g.waehle("dj", t, n) {
					o, c := mische(t[i], andere(t, i, 3))
					bl = append(bl, Item{Q: "Welcher Song ist das?", Opts: o, Correct: c, Song: t[i], Dur: 30 * time.Second})
				}
			} else if eig := g.eigeneMusik(); len(eig) >= 4 {
				t := make([]string, len(eig))
				for i, d := range eig {
					t[i] = titel(d)
				}
				for _, i := range g.waehle(s, t, n) {
					o, c := mische(t[i], andere(t, i, 3))
					bl = append(bl, Item{Q: "Welcher Song ist das?", Opts: o, Correct: c, Datei: eig[i], Dur: 22 * time.Second})
				}
			} else {
				t := make([]string, len(f.Melodien))
				for i, m := range f.Melodien {
					t[i] = m.Titel
				}
				for _, i := range g.waehle(s, t, n) {
					o, c := mische(t[i], andere(t, i, 3))
					bl = append(bl, Item{Q: "Welche Melodie ist das?", Opts: o, Correct: c, Noten: f.Melodien[i].Noten, Tempo: f.Melodien[i].Tempo, Dur: 22 * time.Second})
				}
			}
		case "werwuerde":
			if len(g.players) < 3 {
				continue
			}
			for _, i := range g.waehle(s, f.WerWuerde, n) {
				bl = append(bl, Item{Q: f.WerWuerde[i], Dur: 22 * time.Second})
			}
		case "reaktion":
			for i := 0; i < n; i++ {
				bl = append(bl, Item{Q: "Warte auf Grün, dann sofort tippen!"})
			}
		case "rad":
			var namen, kats []string
			for _, x := range f.Gluecksrad {
				if len(x) >= 2 && radNorm(x[1]) != "" {
					namen, kats = append(namen, x[1]), append(kats, x[0])
				}
			}
			for _, i := range g.waehle(s, namen, n) {
				bl = append(bl, Item{Q: "Glücksrad", A: kats[i], B: namen[i]})
			}
		case "bingo":
			for i := 0; i < n; i++ {
				bl = append(bl, Item{Q: "Bingo"})
			}
		case "durak":
			if len(g.players) < 2 {
				continue
			}
			bl = append(bl, Item{Q: "Durak"})
		case "poker":
			if len(g.players) < 2 {
				continue
			}
			bl = append(bl, Item{Q: "Texas Hold’em"})
		case "mass":
			arten := []string{"winkel", "groesse", "strecke", "flaeche", "zeit", "stadt", "farbe", "menge"}
			for i := 0; i < n; i++ {
				it := Item{Art: arten[g.waehle("massart", arten, 1)[0]], Unit: "%", Dur: 30 * time.Second}
				switch it.Art {
				case "winkel":
					w := 20 + mrand.Intn(150)
					if w%45 == 0 {
						w += 7
					}
					it.Q, it.Value, it.Unit = fmt.Sprintf("Stell einen Winkel von genau %d Grad ein", w), float64(w), "Grad"
				case "strecke":
					w := 11 + mrand.Intn(78)
					if w == 50 {
						w = 53
					}
					it.Q, it.Value = fmt.Sprintf("Triff auf der Linie genau %d Prozent", w), float64(w)
				case "zeit":
					w := 5 + mrand.Intn(10)
					it.Q, it.Value, it.Unit, it.Dur = fmt.Sprintf("Halte den Knopf genau %d Sekunden lang gedrückt", w), float64(w), "Sekunden", 45*time.Second
				case "stadt":
					var namen []string
					for _, x := range staedte {
						namen = append(namen, x.Name)
					}
					j := g.waehle("stadt", namen, 1)[0]
					it.A, it.Q, it.Unit = namen[j], "Wo liegt "+namen[j]+"?", "km"
				case "farbe":
					it.Q, it.Value, it.Unit = "Triff genau diesen Farbton", float64(mrand.Intn(360)), "Grad"
				case "menge":
					bilder := []string{"🍾", "🧨", "🎈", "🍕", "🐧", "🍺", "🌶️", "🎲", "🍓", "🦆"}
					it.A = bilder[g.waehle("menge", bilder, 1)[0]]
					it.Value, it.Unit, it.Dur = float64(25+mrand.Intn(96)), "Stück", 35*time.Second
					it.Q = "Wie viele " + it.A + " sind das?"
				case "flaeche":
					w := []int{2, 3, 4}[mrand.Intn(3)]
					it.Q, it.Value = fmt.Sprintf("Mach die Fläche des gelben Kreises genau %s so groß wie die des weißen", []string{2: "doppelt", 3: "dreimal", 4: "viermal"}[w]), float64(w*100)
				case "groesse":
					var namen []string
					var paare [][]any
					for _, x := range f.Groessen {
						if len(x) >= 6 {
							a, _ := x[1].(string)
							b, _ := x[4].(string)
							namen, paare = append(namen, a+b), append(paare, x)
						}
					}
					for _, j := range g.waehle(s, namen, 1) {
						x := paare[j]
						la, _ := x[2].(float64)
						lb, _ := x[5].(float64)
						if la <= 0 {
							continue
						}
						it.A, _ = x[0].(string)
						it.B, _ = x[3].(string)
						it.Q = fmt.Sprintf("%s neben %s: Stell die richtige Größe ein", x[4], x[1])
						it.Value = math.Round(lb/la*1000) / 10
					}
					if it.Q == "" {
						continue
					}
				}
				bl = append(bl, it)
			}
		case "pferde":
			for i := 0; i < n; i++ {
				bl = append(bl, Item{Q: "Welches Pferd gewinnt?", Opts: []string{"Pik", "Herz", "Karo", "Kreuz"}, Dur: 20 * time.Second})
			}
		case "wolke":
			fr := g.set.Wolke
			if len(fr) == 0 {
				for _, i := range g.waehle(s, f.Wolke, n) {
					fr = append(fr, f.Wolke[i])
				}
			}
			for _, q := range fr {
				bl = append(bl, Item{Q: q, Dur: 45 * time.Second})
			}
		case "tippen":
			for i := 0; i < n; i++ {
				bl = append(bl, Item{Q: "Tippe so schnell du kannst!"})
			}
		}
		for i := range bl {
			bl[i].Game = s
			bl[i].First = i == 0
			bl[i].Last = i == len(bl)-1
		}
		out = append(out, bl...)
	}
	return out
}

// Pferderennen: Asse sind die Pferde, der Rest ist der Stapel.
const etappen = 6
const zugDauer = 1600 * time.Millisecond

var farben = []string{"♠", "♥", "♦", "♣"}

type Zug struct {
	Seite int    `json:"seite"` // -1 = Karte vom Stapel, sonst Nummer der Seitenkarte
	Karte string `json:"karte"`
	Farbe int    `json:"farbe"`
	Pos   [4]int `json:"pos"`
}

func macheRennen() []Zug {
	type karte struct {
		n string
		f int
	}
	var st []karte
	for f := range farben {
		for _, n := range []string{"2", "3", "4", "5", "6", "7", "8", "9", "10", "B", "D", "K"} {
			st = append(st, karte{n, f})
		}
	}
	mrand.Shuffle(len(st), func(a, b int) { st[a], st[b] = st[b], st[a] })
	seite, stapel := st[:etappen], st[etappen:]
	var pos [4]int
	var out []Zug
	offen := 0
	for i := 0; ; i++ {
		k := stapel[i%len(stapel)]
		pos[k.f]++
		out = append(out, Zug{-1, k.n + farben[k.f], k.f, pos})
		if pos[k.f] > etappen {
			return out
		}
		// Erreicht ein Pferd als erstes eine neue Etappe, wird deren Seitenkarte
		// aufgedeckt: Das Pferd dieser Farbe geht einen Schritt zurück.
		if pos[k.f] > offen {
			s := seite[offen]
			pos[s.f] = max(0, pos[s.f]-1)
			out = append(out, Zug{offen, s.n + farben[s.f], s.f, pos})
			offen++
		}
	}
}

// Chips: Alle starten jedes Rennen mit startChips und zahlen den Grundeinsatz.
// Wird erhöht, muss man mitgehen oder ist bei der nächsten Karte draußen.
const startChips = 1000
const grundEinsatz = 100

func (g *Game) mitChips() bool { return g.set.Chips && g.set.Hand }

func (g *Game) hoechster() int {
	m := 0
	for id, e := range g.einsatz {
		if !g.raus[id] {
			m = max(m, e)
		}
	}
	return m
}

func (g *Game) zoegernde() []*Player {
	var l []*Player
	h := g.hoechster()
	for _, p := range g.liste() {
		if e, ok := g.einsatz[p.ID]; ok && !g.raus[p.ID] && e < h {
			l = append(l, p)
		}
	}
	return l
}

func (g *Game) pot() int {
	s := 0
	for _, e := range g.einsatz {
		s += e
	}
	return s
}

// Erhöhen geht nur, bis das erste Pferd Stufe 4 erreicht.
func (g *Game) erhoehbar() bool {
	n := g.gelaufen()
	if n == 0 {
		return true
	}
	for _, z := range g.rennen[:n] {
		for _, p := range z.Pos {
			if p >= 4 {
				return false
			}
		}
	}
	return true
}

func (g *Game) zahleAus(sieger int) map[int]int {
	aktiv, gewinner, summe := []int{}, []int{}, 0
	for id := range g.einsatz {
		if !g.raus[id] {
			aktiv = append(aktiv, id)
			if int(g.answers[id].V) == sieger {
				gewinner = append(gewinner, id)
				summe += g.einsatz[id]
			}
		}
	}
	if len(aktiv) == 1 { // alle anderen sind ausgestiegen: Pot ohne Zeigen
		gewinner, summe = aktiv, g.einsatz[aktiv[0]]
	}
	if len(gewinner) == 0 { // niemand lag richtig: Pot zurück an alle, die noch dabei sind
		gewinner = aktiv
		for _, id := range aktiv {
			summe += g.einsatz[id]
		}
	}
	out := map[int]int{}
	for _, id := range gewinner {
		out[id] = g.pot() * g.einsatz[id] / summe
	}
	return out
}

func (g *Game) gelaufen() int {
	if g.set.Hand {
		return g.zugNr
	}
	now := time.Now()
	if g.paused {
		now = g.pausedAt
	}
	return min(len(g.rennen), int(now.Sub(g.begin)/zugDauer))
}

type Wort struct {
	T string `json:"t"`
	N int    `json:"n"`
}

func (g *Game) wolke() []Wort {
	ids := make([]int, 0, len(g.texte))
	for id := range g.texte {
		ids = append(ids, id)
	}
	sort.Ints(ids)
	var out []Wort
	idx := map[string]int{}
	for _, id := range ids {
		for _, t := range g.texte[id] {
			k := strings.ToLower(t)
			if i, ok := idx[k]; ok {
				out[i].N++
			} else {
				idx[k] = len(out)
				out = append(out, Wort{t, 1})
			}
		}
	}
	return out
}

func (g *Game) wechsel(phase string, d time.Duration) {
	g.phase = phase
	g.step++
	g.begin = time.Now()
	g.end = time.Time{}
	if d > 0 {
		g.end = g.begin.Add(d)
	}
}

func (g *Game) zeige() {
	if g.items[g.idx].First {
		g.vorher = map[int]int{}
		for _, p := range g.players {
			g.vorher[p.ID] = p.Score
		}
		g.wechsel("intro", 6*time.Second)
	} else {
		g.spiele()
	}
}

func (g *Game) spiele() {
	it := &g.items[g.idx]
	if it.Song != "" && g.phase != "dj" {
		g.wechsel("dj", 0) // wartet, bis der DJ den Song gestartet hat
		return
	}
	if it.Game == "rad" {
		g.answers = map[int]Answer{}
		g.wechsel("rad", 0)
		g.radStart()
		return
	}
	if it.Game == "mio" {
		g.answers = map[int]Answer{}
		g.wechsel("mio", 0)
		g.mioStart()
		return
	}
	if it.Game == "bingo" {
		g.answers = map[int]Answer{}
		g.wechsel("bingo", 0)
		g.bingoStart()
		return
	}
	if it.Game == "durak" {
		g.answers = map[int]Answer{}
		g.wechsel("durak", 0)
		g.durakStart()
		return
	}
	if it.Game == "poker" {
		g.answers = map[int]Answer{}
		g.wechsel("poker", 0)
		g.pokerStart()
		return
	}
	g.answers, g.texte = map[int]Answer{}, map[int][]string{}
	d := it.Dur
	g.goAt = time.Time{}
	switch it.Game {
	case "reaktion":
		w := time.Duration(3000+mrand.Intn(5000)) * time.Millisecond
		g.goAt = time.Now().Add(w)
		d = w + 4*time.Second
	case "tippen":
		g.goAt = time.Now().Add(4 * time.Second)
		d = 13500 * time.Millisecond // 8 s tippen + kurze Nachlaufzeit fürs WLAN
	case "werwuerde":
		it.Opts, it.OptIDs = nil, nil
		for _, p := range g.liste() {
			it.Opts = append(it.Opts, p.Emoji+" "+p.Name)
			it.OptIDs = append(it.OptIDs, p.ID)
		}
	}
	g.wechsel("play", d)
}

func (g *Game) liste() []*Player {
	l := make([]*Player, 0, len(g.players))
	for _, p := range g.players {
		l = append(l, p)
	}
	sort.Slice(l, func(a, b int) bool { return l[a].ID < l[b].ID })
	return l
}

func (g *Game) byID(id int) *Player {
	for _, p := range g.players {
		if p.ID == id {
			return p
		}
	}
	return nil
}

func da(p *Player) bool { return time.Since(p.Seen) < 6*time.Second }

func (g *Game) werte() {
	it := g.items[g.idx]
	for _, p := range g.players {
		p.Delta = 0
	}
	gib := func(id, pts int) {
		if p := g.byID(id); p != nil {
			p.Delta = pts
			p.Score += pts
		}
	}
	switch it.Game {
	case "quiz", "emoji", "musik", "wahrfalsch":
		tot := g.end.Sub(g.begin).Seconds()
		if tot <= 0 {
			tot = 1
		}
		for id, a := range g.answers {
			if int(a.V) == it.Correct {
				r := 1 - a.T.Sub(g.begin).Seconds()/tot
				gib(id, 500+int(500*math.Max(0, math.Min(1, r))))
			}
		}
		if it.Song != "" {
			for _, p := range g.liste() {
				if p.Host {
					gib(p.ID, 500)
				}
			}
		}
	case "pferde":
		if g.mitChips() {
			gewinn := g.zahleAus(it.Correct)
			for id, e := range g.einsatz {
				gib(id, startChips-e+gewinn[id]) // übrige Chips werden Punkte
			}
			break
		}
		pos := g.rennen[len(g.rennen)-1].Pos
		zweiter := 0
		for i, p := range pos {
			if i != it.Correct {
				zweiter = max(zweiter, p)
			}
		}
		for id, a := range g.answers {
			if int(a.V) == it.Correct {
				gib(id, 1000)
			} else if pos[int(a.V)] == zweiter {
				gib(id, 300)
			}
		}
	case "rad":
		for id, v := range g.rad.stand {
			gib(id, v)
		}
	case "mio":
		for id, v := range g.mio.punkte() {
			gib(id, v)
		}
	case "bingo":
		for i, id := range g.bingo.sieger {
			gib(id, g.bingo.punkte(i))
		}
	case "durak":
		for id := range g.durak.gespielt {
			gib(id, g.durak.punkte[id])
		}
	case "poker":
		for _, s := range g.poker.sitze {
			gib(s.id, s.chips)
		}
	case "wolke":
		n := map[string]int{}
		for _, w := range g.wolke() {
			n[strings.ToLower(w.T)] = w.N
		}
		for id, ts := range g.texte {
			pts := 0
			for _, t := range ts {
				if n[strings.ToLower(t)] > 1 {
					pts += 200
				}
			}
			gib(id, pts)
		}
	case "werwuerde":
		cnt := map[int]int{}
		best := 0
		for _, a := range g.answers {
			cnt[int(a.V)]++
			best = max(best, cnt[int(a.V)])
		}
		for id, a := range g.answers {
			if cnt[int(a.V)] == best {
				gib(id, 400)
			}
		}
	default: // Rangliste: der Beste bekommt 1000, der Letzte 100
		r := g.rang()
		n := len(r)
		platz := 0
		for i, x := range r {
			if i > 0 && x.d != r[i-1].d {
				platz = i
			}
			pts := 1000
			if n > 1 {
				pts = 1000 - 900*platz/(n-1)
			}
			gib(x.id, pts)
		}
	}
}

type rangE struct {
	id int
	v  float64
	d  float64
}

func (g *Game) rang() []rangE {
	it := g.items[g.idx]
	var r []rangE
	for id, a := range g.answers {
		switch it.Game {
		case "schaetzen", "mass":
			d := math.Abs(a.V - it.Value)
			if it.Art == "farbe" && d > 180 {
				d = 360 - d // der Farbkreis hat keinen Anfang
			}
			r = append(r, rangE{id, a.V, d})
		case "reaktion":
			if a.V >= 0 {
				r = append(r, rangE{id, a.V, a.V})
			}
		case "tippen":
			if a.V > 0 {
				r = append(r, rangE{id, a.V, -a.V})
			}
		}
	}
	sort.Slice(r, func(a, b int) bool {
		if r[a].d != r[b].d {
			return r[a].d < r[b].d
		}
		return r[a].id < r[b].id
	})
	return r
}

func (g *Game) weiter() {
	if g.phase == "race" && g.set.Hand {
		if time.Since(g.zugAb) < 600*time.Millisecond {
			return // doppeltes Tippen deckt nicht zwei Karten auf
		}
		g.zugAb = time.Now()
		if g.mitChips() {
			for _, p := range g.zoegernde() {
				g.raus[p.ID] = true
			}
		}
		if g.zugNr < len(g.rennen) {
			g.zugNr++
			return
		}
	}
	auto := func(d time.Duration) time.Duration {
		if g.set.Auto {
			return d
		}
		return 0
	}
	switch g.phase {
	case "rad":
		if g.rad.status == "start" {
			g.radStartWurf()
		} else if g.rad.status == "reihe" {
			g.rad.bis = time.Now()
		} else if g.rad.status != "startdreht" && g.rad.status != "dreht" && g.rad.status != "fertig" {
			g.radNaechste("Weiter geht’s")
		}
	case "mio":
		g.mioWeiter()
	case "bingo":
		g.bingoWeiter()
	case "durak":
		if g.durak.status == "ende" {
			g.durakNaechste()
		}
	case "poker":
		g.pokerSchalte()
	case "intro", "dj":
		g.spiele()
	case "play", "race":
		if g.phase == "play" && g.items[g.idx].Game == "pferde" {
			g.rennen = macheRennen()
			g.items[g.idx].Correct = g.rennen[len(g.rennen)-1].Farbe
			g.zugNr = 0
			g.einsatz, g.raus = map[int]int{}, map[int]bool{}
			if g.mitChips() {
				for id := range g.answers {
					g.einsatz[id] = grundEinsatz
				}
			}
			if g.set.Hand {
				g.wechsel("race", 0)
			} else {
				g.wechsel("race", time.Duration(len(g.rennen))*zugDauer+3*time.Second)
			}
			return
		}
		g.werte()
		g.verbuche()
		g.wechsel("reveal", auto(9*time.Second))
	case "reveal":
		if g.idx == len(g.items)-1 {
			g.rundensieg()
			g.wechsel("final", 0)
		} else if g.items[g.idx].Last {
			g.wechsel("board", auto(9*time.Second))
		} else {
			g.idx++
			g.zeige()
		}
	case "board":
		g.idx++
		g.zeige()
	case "final":
		g.wechsel("lobby", 0)
	}
}

func (g *Game) pause(an bool) {
	if an == g.paused || g.phase == "lobby" || g.phase == "final" {
		return
	}
	if an {
		if g.phase == "play" && !g.goAt.IsZero() {
			return // Reaktion/Tippen laufen in Echtzeit auf den Handys
		}
		g.paused, g.pausedAt = true, time.Now()
		return
	}
	d := time.Since(g.pausedAt)
	g.paused = false
	g.begin = g.begin.Add(d)
	if !g.end.IsZero() {
		g.end = g.end.Add(d)
	}
	if g.phase == "rad" {
		g.rad.bis = g.rad.bis.Add(d)
	}
	if g.phase == "mio" {
		g.mio.bis = g.mio.bis.Add(d)
	}
	if g.phase == "bingo" {
		g.bingo.bis = g.bingo.bis.Add(d)
	}
	if g.phase == "durak" {
		g.durak.bis = g.durak.bis.Add(d)
	}
	if g.phase == "poker" {
		g.poker.seit = g.poker.seit.Add(d)
		if !g.poker.bis.IsZero() {
			g.poker.bis = g.poker.bis.Add(d)
		}
	}
	for id, a := range g.answers {
		a.T = a.T.Add(d)
		g.answers[id] = a
	}
}

func (g *Game) tick() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.mordTick()
	if g.paused || g.mord != nil && g.mord.B != "" {
		return
	}
	if g.phase == "rad" {
		g.radTick()
		return
	}
	if g.phase == "mio" {
		g.mioTick()
		return
	}
	if g.phase == "bingo" {
		g.bingoTick()
		return
	}
	if g.phase == "durak" {
		g.durakTick()
		return
	}
	if g.phase == "poker" {
		g.pokerTick()
		return
	}
	if g.phase == "play" && g.items[g.idx].Game != "tippen" {
		n, alle := 0, true
		for _, p := range g.players {
			if a, ok := g.answers[p.ID]; ok && (g.items[g.idx].Game != "wolke" || a.V >= 3) {
				n++
			} else if da(p) && !(p.Host && g.items[g.idx].Song != "") {
				alle = false
			}
		}
		if n > 0 && alle && time.Since(g.begin) > 1500*time.Millisecond {
			g.weiter()
			return
		}
	}
	if !g.end.IsZero() && time.Now().After(g.end) {
		g.weiter()
	}
}

func (g *Game) start() string {
	if len(g.players) == 0 {
		return "Es ist noch niemand dabei."
	}
	it := g.baue()
	if len(it) == 0 && g.set.Einzel == "musik" && g.set.Stumm {
		return "Musik erkennen braucht Ton. Schalte den Ton ein oder nimm einen DJ dazu."
	}
	if len(it) == 0 {
		return "Bitte mindestens ein Spiel auswählen. „Wer würde eher“ braucht drei Leute, Poker und Durak zwei."
	}
	for _, p := range g.players {
		p.Score, p.Delta = 0, 0
	}
	g.items, g.idx, g.paused = it, 0, false
	g.zeige()
	return ""
}

func (g *Game) rest() (int64, int64) {
	now := time.Now()
	if g.paused {
		now = g.pausedAt
	}
	r, tot := int64(-1), int64(0)
	if !g.end.IsZero() {
		r = max(0, g.end.Sub(now).Milliseconds())
		tot = g.end.Sub(g.begin).Milliseconds()
	}
	return r, tot
}

type M map[string]any

func (g *Game) gemeinsam() M {
	r, tot := g.rest()
	m := M{"phase": g.phase, "step": g.step, "rest": r, "total": tot, "paused": g.paused, "set": g.set}
	if g.phase != "lobby" && g.phase != "final" {
		it := g.items[g.idx]
		m["game"], m["nr"], m["von"] = it.Game, g.idx+1, len(g.items)
		if g.phase == "rad" {
			m["rad"] = g.radInfo()
		}
		if it.Game == "mio" && (g.phase == "mio" || g.phase == "reveal") {
			m["mio"] = g.mioInfo()
		}
		if it.Game == "bingo" && (g.phase == "bingo" || g.phase == "reveal") {
			m["bingo"] = g.bingoInfo()
		}
		if it.Game == "durak" && (g.phase == "durak" || g.phase == "reveal") {
			m["durak"] = g.durakInfo()
		}
		if it.Game == "poker" && (g.phase == "poker" || g.phase == "reveal") {
			m["poker"] = g.pokerInfo()
		}
		if g.phase == "race" {
			m["opts"], m["zuege"], m["etappen"] = it.Opts, g.rennen[:g.gelaufen()], etappen
			if g.set.Hand {
				m["offen"] = g.set.Offen
				m["knopf"] = "Zur Auswertung"
				if n := g.gelaufen(); n < len(g.rennen) {
					m["knopf"] = "Nächste Karte aufdecken"
					if g.rennen[n].Seite >= 0 {
						m["knopf"] = "Seitenkarte aufdecken!"
					}
				}
				if g.mitChips() {
					m["chips"], m["pot"], m["max"], m["hoch"] = true, g.pot(), g.hoechster(), g.erhoehbar()
					switch z := g.zoegernde(); len(z) {
					case 0:
					case 1:
						m["knopf"] = "Weiter (" + z[0].Name + " steigt aus)"
					default:
						m["knopf"] = fmt.Sprintf("Weiter (%d steigen aus)", len(z))
					}
				}
			}
		}
		if g.phase == "play" || g.phase == "reveal" {
			m["q"], m["opts"], m["unit"] = it.Q, it.Opts, it.Unit
			if it.Game == "rad" {
				m["q"] = it.B
			}
			if it.Stufe > 0 {
				m["stufe"] = it.Stufe
			}
			if it.Art != "" {
				m["art"], m["a"], m["b"] = it.Art, it.A, it.B
			}
			if g.phase == "play" && !g.goAt.IsZero() {
				m["goIn"] = time.Until(g.goAt).Milliseconds()
			}
		}
	}
	return m
}

func (g *Game) platz(p *Player) int {
	n := 1
	for _, o := range g.players {
		if o.Score > p.Score {
			n++
		}
	}
	return n
}

func (g *Game) loesung(it Item) M {
	m := M{"correct": it.Correct, "value": it.Value, "info": it.Info}
	if it.Game == "werwuerde" {
		st := make([]int, len(it.Opts))
		for _, a := range g.answers {
			if i := int(a.V); i >= 0 && i < len(st) {
				st[i]++
			}
		}
		m["stimmen"] = st
	}
	return m
}

func adressen(port int) []string {
	var out []string
	seen := map[string]bool{}
	add := func(ip net.IP) {
		ip = ip.To4()
		if ip == nil || ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsUnspecified() || seen[ip.String()] {
			return
		}
		seen[ip.String()] = true
		out = append(out, fmt.Sprintf("http://%s:%d", ip, port))
	}
	// Adresse der Standardroute zuerst (es wird dabei nichts gesendet)
	if c, err := net.Dial("udp4", "192.0.2.1:9"); err == nil {
		add(c.LocalAddr().(*net.UDPAddr).IP)
		c.Close()
	}
	as, _ := net.InterfaceAddrs()
	for _, a := range as {
		if n, ok := a.(*net.IPNet); ok {
			add(n.IP)
		}
	}
	return out
}

func antwort(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(v)
}
func fehler(w http.ResponseWriter, code int, s string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(M{"error": s})
}
func lies(w http.ResponseWriter, r *http.Request, v any) bool {
	if r.Method != "POST" || !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		fehler(w, 400, "Ungültige Anfrage")
		return false
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 65536)).Decode(v) != nil {
		fehler(w, 400, "Ungültige Anfrage")
		return false
	}
	return true
}
func kuerze(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) > n {
		r = r[:n]
	}
	return strings.TrimSpace(string(r))
}
func zufall() string {
	b := make([]byte, 12)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func (g *Game) routen() http.Handler {
	mux := http.NewServeMux()
	var web fs.FS
	web, _ = fs.Sub(eingebaut, "web")
	if st, err := os.Stat(filepath.Join(g.dir, "web")); err == nil && st.IsDir() {
		web = os.DirFS(filepath.Join(g.dir, "web"))
	}
	seite := func(n string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			http.ServeFileFS(w, r, web, n)
		}
	}
	mux.HandleFunc("/{$}", func(w http.ResponseWriter, r *http.Request) {
		// Gleiche Adresse für alle: Handys bekommen die Spielerseite, große Geräte den Fernseher.
		w.Header().Set("Vary", "User-Agent")
		if handy(r.UserAgent()) {
			seite("handy.html")(w, r)
		} else {
			seite("tv.html")(w, r)
		}
	})
	mux.HandleFunc("/m", seite("handy.html"))
	mux.HandleFunc("/api/tvcode", g.tvCodeRoute)
	mux.HandleFunc("/api/mio", g.mioRoute)
	mux.HandleFunc("/api/gedaechtnis", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Key") != g.key {
			fehler(w, 401, "Falscher TV-Schlüssel")
			return
		}
		g.mu.Lock()
		defer g.mu.Unlock()
		antwort(w, M{"text": g.gedaechtnis()})
	})
	mux.HandleFunc("/tv", seite("tv.html"))
	mux.HandleFunc("/qrcode.js", seite("qrcode.js"))

	mux.HandleFunc("/api/join", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Token, Name, Emoji string }
		if !lies(w, r, &in) {
			return
		}
		name, em := kuerze(in.Name, 14), kuerze(in.Emoji, 8)
		if name == "" {
			fehler(w, 400, "Bitte gib einen Namen ein.")
			return
		}
		g.mu.Lock()
		defer g.mu.Unlock()
		p := g.players[in.Token]
		if p == nil {
			if len(g.players) >= 80 {
				fehler(w, 400, "Die Runde ist voll.")
				return
			}
			in.Token = zufall()
			g.nextID++
			p = &Player{ID: g.nextID}
			g.players[in.Token] = p
		}
		basis := name
		for i := 2; ; i++ {
			frei := true
			for _, o := range g.players {
				if o != p && strings.EqualFold(o.Name, name) {
					frei = false
				}
			}
			if frei {
				break
			}
			name = basis + " " + strconv.Itoa(i)
		}
		if alt, neu := strings.ToLower(p.Name), strings.ToLower(name); p.Name != "" && alt != neu && g.abend[alt] != nil && g.abend[neu] == nil {
			g.abend[neu] = g.abend[alt] // Umbenennen nimmt die Siege mit
			delete(g.abend, alt)
			g.abend[neu].Name, g.abend[neu].Emoji = name, em
		}
		p.Name, p.Emoji, p.Seen = name, em, time.Now()
		g.mordNeu(p)
		antwort(w, M{"token": in.Token})
	})

	mux.HandleFunc("/api/einsatz", func(w http.ResponseWriter, r *http.Request) {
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
		if g.phase != "race" || in.Step != g.step || g.paused || !g.mitChips() || g.einsatz[p.ID] == 0 || g.raus[p.ID] {
			fehler(w, 409, "Das geht gerade nicht.")
			return
		}
		switch in.Art {
		case "mit":
			g.einsatz[p.ID] = g.hoechster()
		case "hoch":
			if !g.erhoehbar() {
				fehler(w, 409, "Erhöhen ist nicht mehr möglich.")
				return
			}
			if in.N != 100 && in.N != 200 && in.N != startChips {
				fehler(w, 400, "Ungültiger Einsatz")
				return
			}
			g.einsatz[p.ID] = min(startChips, g.hoechster()+in.N)
		case "raus":
			g.raus[p.ID] = true
		}
		antwort(w, M{"ok": true})
	})

	mux.HandleFunc("/api/rad", g.radRoute)
	mux.HandleFunc("/api/poker", g.pokerRoute)
	mux.HandleFunc("/api/durak", g.durakRoute)
	mux.HandleFunc("/api/bingo", g.bingoRoute)
	mux.HandleFunc("/api/mord", g.mordRoute)
	mux.HandleFunc("/api/mordsicherung", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Key") != g.key {
			fehler(w, 401, "Falscher TV-Schlüssel")
			return
		}
		g.mu.Lock()
		defer g.mu.Unlock()
		antwort(w, M{"text": g.mordSichern()})
	})
	mux.HandleFunc("/api/pin", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Pin, Token, Pass string }
		if !lies(w, r, &in) {
			return
		}
		g.mu.Lock()
		defer g.mu.Unlock()
		if in.Pass != "" { // schon einmal freigeschalteter Fernseher
			if g.pin == "" || subtle.ConstantTimeCompare([]byte(in.Pass), []byte(g.tvPass())) != 1 {
				fehler(w, 403, "Bitte neu freischalten.")
				return
			}
			antwort(w, M{"key": g.key, "pass": g.tvPass()})
			return
		}
		if time.Since(g.fehlAb) > time.Minute {
			g.fehl, g.fehlAb = 0, time.Now()
		}
		if g.pin == "" || g.fehl >= 8 {
			fehler(w, 429, "Zu viele Versuche. Bitte eine Minute warten.")
			return
		}
		if subtle.ConstantTimeCompare([]byte(strings.TrimSpace(in.Pin)), []byte(g.pin)) != 1 {
			g.fehl++
			fehler(w, 403, "Die PIN stimmt nicht.")
			return
		}
		if in.Token != "" {
			if p := g.players[in.Token]; p != nil {
				p.Host = true
			}
			antwort(w, M{"ok": true})
			return
		}
		antwort(w, M{"key": g.key, "pass": g.tvPass()})
	})

	mux.HandleFunc("/api/me", func(w http.ResponseWriter, r *http.Request) {
		g.mu.Lock()
		defer g.mu.Unlock()
		p := g.players[r.Header.Get("X-Token")]
		if p == nil {
			fehler(w, 401, "Nicht angemeldet")
			return
		}
		p.Seen = time.Now()
		m := g.gemeinsam()
		m["name"], m["emoji"], m["score"], m["delta"], m["host"] = p.Name, p.Emoji, p.Score, p.Delta, p.Host
		m["pin"], m["selbst"] = g.pin != "", p.ID
		if g.mord != nil {
			m["mo"] = g.mordMein(p.ID)
		}
		if g.rad != nil && (g.phase == "rad" || g.phase == "reveal") {
			m["dran"], m["stand"] = g.rad.wer() == p.ID && g.rad.status != "reihe", g.rad.stand[p.ID]
		}
		if g.phase == "mio" {
			m["mi"] = g.mioMein(p.ID)
		}
		if p.Host && g.phase == "lobby" {
			ps := []M{}
			for _, o := range g.liste() {
				ps = append(ps, M{"id": o.ID, "name": o.Name, "emoji": o.Emoji, "host": o.Host, "da": da(o)})
			}
			m["leute"], m["cloud"] = ps, g.extern != ""
		}
		if g.phase == "bingo" {
			m["bg"] = g.bingoMein(p.ID)
		}
		if g.phase == "durak" {
			m["dk"] = g.durakMein(p.ID)
		}
		if g.phase == "poker" {
			m["pk"] = g.pokerMein(p.ID)
		}
		if p.Host && (g.phase == "dj" || g.phase == "play") {
			m["song"] = g.items[g.idx].Song
		}
		m["platz"], m["anzahl"] = g.platz(p), len(g.players)
		if g.phase == "play" || g.phase == "reveal" || g.phase == "race" {
			m["texte"] = g.texte[p.ID]
			if it := g.items[g.idx]; it.Game == "pferde" && g.phase != "play" && g.mitChips() {
				if e, ok := g.einsatz[p.ID]; ok {
					m["einsatz"], m["raus"] = e, g.raus[p.ID]
				}
			}
			if a, ok := g.answers[p.ID]; ok {
				m["mine"] = a.V
			}
		}
		if g.phase == "reveal" {
			m["loesung"] = g.loesung(g.items[g.idx])
		}
		antwort(w, m)
	})

	mux.HandleFunc("/api/answer", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Token string
			Step  int
			V     float64
			Text  string
			X, Y  float64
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
		if g.phase != "play" || in.Step != g.step || g.paused {
			fehler(w, 409, "Zu spät")
			return
		}
		it := g.items[g.idx]
		if it.Song != "" && p.Host {
			fehler(w, 409, "Schon geantwortet")
			return
		}
		_, schon := g.answers[p.ID]
		switch it.Game {
		case "tippen":
			if time.Now().Before(g.goAt) || in.V < g.answers[p.ID].V {
				antwort(w, M{"ok": true})
				return
			}
			in.V = math.Min(250, math.Floor(in.V))
		case "schaetzen":
		case "wolke":
			t := kuerze(in.Text, 24)
			ts := g.texte[p.ID]
			if t == "" || len(ts) >= 3 {
				fehler(w, 400, "Das geht nicht")
				return
			}
			for _, x := range ts {
				if strings.EqualFold(x, t) {
					fehler(w, 400, "Das hast du schon geschrieben")
					return
				}
			}
			g.texte[p.ID] = append(ts, t)
			in.V = float64(len(ts) + 1)
		case "mass":
			if schon {
				fehler(w, 409, "Schon geantwortet")
				return
			}
			in.V = math.Round(math.Max(0, math.Min(1000, in.V))*100) / 100
			if it.Art == "stadt" {
				in.X, in.Y = math.Max(0, math.Min(1, in.X)), math.Max(0, math.Min(1, in.Y))
				for _, x := range staedte {
					if x.Name == it.A {
						in.V = math.Round(kartenKm(x, in.X, in.Y))
					}
				}
			}
		case "reaktion":
			if schon {
				fehler(w, 409, "Schon geantwortet")
				return
			}
			if in.V >= 0 && time.Now().Before(g.goAt) {
				in.V = -1
			}
		default:
			if schon {
				fehler(w, 409, "Schon geantwortet")
				return
			}
			if in.V != math.Floor(in.V) || in.V < 0 || int(in.V) >= len(it.Opts) {
				fehler(w, 400, "Ungültige Antwort")
				return
			}
		}
		g.answers[p.ID] = Answer{V: in.V, X: in.X, Y: in.Y, T: time.Now()}
		antwort(w, M{"ok": true})
	})

	mux.HandleFunc("/api/tv", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Key") != g.key {
			w.Header().Set("X-Pin", strconv.FormatBool(g.pin != ""))
			fehler(w, 401, "Falscher TV-Schlüssel")
			return
		}
		g.mu.Lock()
		defer g.mu.Unlock()
		m := g.gemeinsam()
		var ps []M
		for _, p := range g.liste() {
			a, ok := g.answers[p.ID]
			x := M{"id": p.ID, "name": p.Name, "emoji": p.Emoji, "score": p.Score, "delta": p.Delta, "host": p.Host, "da": da(p), "ok": ok && g.phase == "play"}
			if (g.phase == "race" || g.phase == "reveal") && g.items[g.idx].Game == "pferde" {
				if ok && (g.set.Offen || g.phase == "reveal") {
					x["wette"] = int(a.V)
				}
				if e, da := g.einsatz[p.ID]; da {
					x["einsatz"], x["raus"], x["offen"] = e, g.raus[p.ID], !g.raus[p.ID] && e < g.hoechster()
				}
			}
			ps = append(ps, x)
		}
		m["players"], m["problem"], m["gv"] = ps, g.problem, g.usedN
		if g.mord != nil {
			x := g.mordInfo()
			x["v"] = g.mord.V
			m["mo"] = x
		}
		if g.phase == "lobby" {
			m["urls"], m["songs"], m["cloud"] = adressen(g.port), len(g.eigeneMusik()), g.extern != ""
			m["abend"], m["abendweg"] = g.rangliste(), g.abendWeg && len(g.abend) == 0
			if g.extern != "" {
				m["urls"] = []string{g.extern}
			}
		}
		if g.rad != nil && (g.phase == "rad" || g.phase == "reveal" && g.items[g.idx].Game == "rad") {
			m["radstand"] = g.radStand()
		}
		if g.phase == "play" || g.phase == "reveal" {
			it := g.items[g.idx]
			if it.Game == "wolke" {
				m["wolke"] = g.wolke()
			}
			m["noten"], m["tempo"] = it.Noten, it.Tempo
			if it.Art == "farbe" || it.Art == "menge" {
				m["wert"] = it.Value // nur der Fernseher zeigt Farbe und Menge
			}
			if it.Art == "stadt" && g.phase == "reveal" {
				os := []M{}
				for id, a := range g.answers {
					os = append(os, M{"id": id, "x": a.X, "y": a.Y})
				}
				m["orte"] = os
				for _, x := range staedte {
					if x.Name == it.A {
						a, b := kartenPunkt(x)
						m["ort"] = []float64{a, b}
					}
				}
			}
			if it.Datei != "" {
				m["datei"] = "/musik/" + url.PathEscape(it.Datei) + "?key=" + g.key
			}
			if g.phase == "reveal" || it.Game == "tippen" {
				var rs []M
				for _, x := range g.rang() {
					rs = append(rs, M{"id": x.id, "v": x.v})
				}
				m["rang"] = rs
			}
			if g.phase == "reveal" {
				m["loesung"] = g.loesung(it)
				v := map[int]float64{}
				for id, a := range g.answers {
					v[id] = a.V
				}
				m["antworten"] = v
			}
		}
		antwort(w, m)
	})

	mux.HandleFunc("/api/host", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Key, Token, Action string
			Text               string
			ID                 int
			An                 bool
			Set                *Settings
			Abend              []Abend
			IDs                []int
			Anzahl, Ruhe       int
		}
		if !lies(w, r, &in) {
			return
		}
		g.mu.Lock()
		defer g.mu.Unlock()
		tv := in.Key == g.key
		p := g.players[in.Token]
		if !tv && (p == nil || !p.Host) {
			fehler(w, 403, "Nur für die Spielleitung")
			return
		}
		if g.mord != nil && g.mord.B != "" {
			switch in.Action {
			case "start", "next", "pause", "ende", "radende", "mioende", "bingoende", "durakzeit", "durakende", "pokerende":
				antwort(w, M{"ok": true}) // während der Bühne ruht das andere Spiel
				return
			}
		}
		switch in.Action {
		case "mordstart":
			if g.phase != "lobby" {
				fehler(w, 400, "Das Mörderspiel startet von der Startseite aus.")
				return
			}
			if e := g.mordStart(in.IDs, in.Anzahl, in.Ruhe); e != "" {
				fehler(w, 400, e)
				return
			}
		case "mordweiter":
			if g.mord != nil && g.mord.B != "" && in.ID == g.mord.Nr {
				g.mordWeiter()
			}
		case "mordrat":
			if g.mord != nil && g.mord.B == "" && g.mord.Wunsch == "" {
				g.mord.Wunsch = "Die Spielleitung"
				g.mord.V++
			}
		case "mordende":
			if g.mord != nil && g.mord.B != "ende" {
				g.mordEnde("abbruch")
			}
		case "mordladen":
			if tv {
				g.mordLaden(in.Text)
			}
		case "set":
			if in.Set != nil {
				var gs []string
				for _, a := range alleSpiele {
					for _, s := range in.Set.Games {
						if s == a {
							gs = append(gs, a)
							break
						}
					}
				}
				wl := []string{}
				for _, q := range in.Set.Wolke {
					if q = kuerze(q, 120); q != "" && len(wl) < 10 {
						wl = append(wl, q)
					}
				}
				einzel := ""
				for _, a := range alleSpiele {
					if a == in.Set.Einzel {
						einzel = a
					}
				}
				takt := 8.5
				if in.Set.Takt > 0 {
					takt = min(30, max(3, in.Set.Takt))
				}
				thema := themen[0]
				for _, t := range themen {
					if t == in.Set.Thema {
						thema = t
					}
				}
				g.set = Settings{Games: gs, Runden: rundenPruef(in.Set.Runden), Einzel: einzel, Takt: takt, Stumm: in.Set.Stumm, Auto: in.Set.Auto, DJ: in.Set.DJ, Hand: in.Set.Hand,
					Chips: in.Set.Chips, Offen: in.Set.Offen, Wolke: wl, Schieb: in.Set.Schieb, Thema: thema, Team: in.Set.Team}
				if g.set.Games == nil {
					g.set.Games = []string{}
				}
			}
		case "start":
			if g.phase != "lobby" {
				break
			}
			if e := g.start(); e != "" {
				fehler(w, 400, e)
				return
			}
		case "next":
			if g.phase == "lobby" || (in.ID != 0 && in.ID != g.step) {
				break // ID = erwarteter Schritt, verhindert doppeltes Weiterschalten
			}
			g.pause(false)
			g.weiter()
		case "abend": // Fernseher stellt die Rangliste nach einem Neustart wieder her
			if tv && len(g.abend) == 0 && len(in.Abend) <= 80 {
				for i := range in.Abend {
					a := in.Abend[i]
					a.Name, a.Emoji = kuerze(a.Name, 20), kuerze(a.Emoji, 8)
					if a.Name != "" {
						g.abend[strings.ToLower(a.Name)] = &a
					}
				}
			}
		case "abendneu":
			g.abend, g.abendWeg = map[string]*Abend{}, true
		case "erinnere": // der Fernseher bringt zurück, was schon gespielt wurde
			if tv {
				g.erinnere(in.Text)
			}
		case "tvfrei":
			if e := g.tvFreigeben(in.Text); e != "" {
				fehler(w, 400, e)
				return
			}
		case "mioende":
			if g.phase == "mio" {
				g.pause(false)
				g.mioEnde()
			}
		case "radende":
			if g.phase == "rad" {
				g.pause(false)
				g.radEnde()
			}
		case "ton":
			g.set.Stumm = !in.An
		case "bingoende":
			if g.phase == "bingo" {
				g.pause(false)
				g.bingoEnde()
			}
		case "durakzeit": // ID = Stand des Tisches, damit nichts doppelt übersprungen wird
			if g.phase == "durak" && !g.paused && g.durak.status != "ende" && in.ID == g.durak.v {
				g.durakZeitUm()
			}
		case "durakende":
			if g.phase == "durak" {
				g.pause(false)
				g.durakEnde()
			}
		case "pokerende":
			if g.phase == "poker" {
				g.pause(false)
				g.pokerEnde()
			}
		case "offen":
			g.set.Offen = in.An
		case "pause":
			g.pause(in.An)
		case "ende":
			if g.phase != "lobby" {
				g.paused = false
				g.wechsel("lobby", 0)
			}
		case "kick":
			for t, o := range g.players {
				if o.ID == in.ID {
					if _, ok := g.einsatz[o.ID]; ok {
						g.raus[o.ID] = true
					}
					delete(g.players, t)
					g.mordWeg(o.ID)
				}
			}
		case "wort": // Begriff aus der Wortwolke entfernen
			for id, ts := range g.texte {
				neu := []string{}
				for _, t := range ts {
					if !strings.EqualFold(t, in.Text) {
						neu = append(neu, t)
					}
				}
				g.texte[id] = neu
			}
		case "krone":
			if o := g.byID(in.ID); o != nil && (p == nil || o != p) {
				o.Host = !o.Host
			}
		}
		antwort(w, M{"ok": true})
	})

	mux.HandleFunc("/musik/{datei}", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("key") != g.key {
			http.NotFound(w, r)
			return
		}
		for _, d := range g.eigeneMusik() { // nur Dateien aus der Liste
			if d == r.PathValue("datei") {
				http.ServeFile(w, r, filepath.Join(g.dir, "musik", d))
				return
			}
		}
		http.NotFound(w, r)
	})
	return mux
}

func (g *Game) uhr() {
	for range time.Tick(100 * time.Millisecond) {
		g.tick()
	}
}

func main() {
	exe, _ := os.Executable()
	dir := filepath.Dir(exe)
	if d := os.Getenv("PARTY_DIR"); d != "" {
		dir = d
	}
	// Poker und Durak (letzte Einträge) dauern länger und sind deshalb anfangs nicht angewählt.
	g := &Game{key: zufall(), players: map[string]*Player{}, phase: "lobby", step: 1, abend: map[string]*Abend{}, used: map[string]int{}, tvCodes: map[string]*tvCode{}, dir: dir,
		answers: map[int]Answer{}, set: Settings{Games: alleSpiele[:len(alleSpiele)-2], Runden: rundenPruef(nil), Takt: 8.5, Auto: true, DJ: true, Hand: true, Chips: true, Wolke: []string{}, Thema: themen[0]}}
	if k := os.Getenv("PARTY_KEY"); k != "" {
		g.key = k
	}
	if p, e := strconv.Atoi(os.Getenv("PORT")); e == nil {
		// Cloud-Betrieb (z. B. Render): Port und Adresse kommen vom Anbieter.
		g.port, g.extern, g.pin = p, strings.TrimSuffix(os.Getenv("RENDER_EXTERNAL_URL"), "/"), os.Getenv("TV_PIN")
		if g.pin == "" {
			var b [4]byte
			rand.Read(b[:])
			g.pin = fmt.Sprintf("%06d", binary.BigEndian.Uint32(b[:])%1000000)
			fmt.Println("TV_PIN ist nicht gesetzt. PIN bis zum nächsten Neustart:", g.pin)
		}
		go g.uhr()
		srv := &http.Server{Addr: fmt.Sprintf(":%d", p), Handler: g.routen(), ReadHeaderTimeout: 10 * time.Second}
		fmt.Println(srv.ListenAndServe())
		os.Exit(1)
	}
	var ln net.Listener
	var err error
	for g.port = 8080; g.port < 8100; g.port++ {
		if ln, err = net.Listen("tcp4", fmt.Sprintf("0.0.0.0:%d", g.port)); err == nil {
			break
		}
	}
	if err != nil {
		fmt.Println("Konnte nicht starten:", err)
		fmt.Println("Enter drücken zum Schließen.")
		fmt.Scanln()
		return
	}
	tv := fmt.Sprintf("http://localhost:%d/tv#%s", g.port, g.key)
	fmt.Println("\n  PARTYSPIEL LÄUFT")
	fmt.Println("\n  Fernseher-Ansicht (öffnet sich von selbst):\n  " + tv)
	fmt.Println("\n  Adresse für die Handys:")
	for _, a := range adressen(g.port) {
		fmt.Println("  " + a)
	}
	fmt.Println("\n  Dieses Fenster offen lassen. Schließen beendet das Spiel.")
	fmt.Println("  Fragt Windows nach der Firewall: private UND öffentliche Netzwerke zulassen.")
	if os.Getenv("PARTY_KEY") == "" {
		switch runtime.GOOS {
		case "windows":
			exec.Command("rundll32", "url.dll,FileProtocolHandler", tv).Start()
		case "darwin":
			exec.Command("open", tv).Start()
		}
	}
	go g.uhr()
	srv := &http.Server{Handler: g.routen(), ReadHeaderTimeout: 10 * time.Second}
	fmt.Println(srv.Serve(ln))
}
