package main

// Millionen-Quiz: Alle antworten gleichzeitig, wer falsch liegt, ist raus. Allein oder in Zweierteams.

import (
	mrand "math/rand"
	"net/http"
	"time"
)

var mioSummen = []int{50, 100, 200, 300, 500, 1000, 2000, 4000, 8000, 16000, 32000, 64000, 125000, 250000, 1000000}

type mioFrage struct {
	q       string
	opts    []string
	richtig int
}

type mioTeam struct {
	ids       []int
	raus      int // Stufe, auf der es vorbei war (0 = noch dabei)
	geschafft int
	wahl      int // -1 = noch nichts
	von       string
	fest      bool
	halb      []int // vom Fifty-fifty gestrichene Antworten der laufenden Frage
	halbWeg   bool
	pubAn     bool
	pubWeg    bool
}

type Mio struct {
	fragen   []mioFrage
	stufe    int    // 1 bis 15
	status   string // frage, aufl
	bis      time.Time
	teams    []*mioTeam
	publikum map[int]int
	letzte   bool // nach dieser Auflösung ist Schluss
	sieger   []*mioTeam
}

func (g *Game) mioStart() {
	m := &Mio{}
	stufen := make([]int, 15)
	for i := range stufen {
		stufen[i] = 1 + i/3
	}
	f := g.ladeFragen()
	for _, q := range g.quizwahl(quizfragen(f.Quiz), stufen) {
		falsch := append([]string{}, q.A[1:]...)
		if len(falsch) > 3 {
			falsch = falsch[:3]
		}
		o, c := mische(q.A[0], falsch)
		m.fragen = append(m.fragen, mioFrage{q.Q, o, c})
	}
	ids := []int{}
	for _, p := range g.liste() {
		if da(p) {
			ids = append(ids, p.ID)
		}
	}
	if g.set.Team && len(ids) >= 3 {
		mrand.Shuffle(len(ids), func(a, b int) { ids[a], ids[b] = ids[b], ids[a] })
		for i := 0; i+1 < len(ids); i += 2 {
			m.teams = append(m.teams, &mioTeam{ids: []int{ids[i], ids[i+1]}})
		}
		if len(ids)%2 == 1 { // die letzte Person macht aus einem Team ein Trio
			t := m.teams[len(m.teams)-1]
			t.ids = append(t.ids, ids[len(ids)-1])
		}
	} else {
		for _, id := range ids {
			m.teams = append(m.teams, &mioTeam{ids: []int{id}})
		}
	}
	g.mio = m
	g.mioNeueFrage()
}

func (g *Game) mioNeueFrage() {
	m := g.mio
	m.stufe++
	m.status, m.bis = "frage", time.Now().Add(time.Duration(25+m.stufe)*time.Second)
	m.publikum = map[int]int{}
	for _, t := range m.teams {
		t.wahl, t.von, t.fest, t.halb, t.pubAn = -1, "", false, nil, false
	}
}

func (m *Mio) dabei() []*mioTeam {
	var l []*mioTeam
	for _, t := range m.teams {
		if t.raus == 0 {
			l = append(l, t)
		}
	}
	return l
}

func (g *Game) mioAufloesen() {
	m := g.mio
	f := m.fragen[m.stufe-1]
	vorher := m.dabei()
	for _, t := range vorher {
		if t.wahl == f.richtig {
			t.geschafft = m.stufe
		} else {
			t.raus = m.stufe
		}
	}
	m.status, m.bis = "aufl", time.Now().Add(8*time.Second)
	if noch := m.dabei(); len(noch) == 0 {
		m.letzte, m.sieger = true, vorher // alle gleichzeitig raus: sie teilen sich den Sieg
	} else if m.stufe == len(m.fragen) {
		m.letzte, m.sieger = true, noch
	}
}

func (g *Game) mioTick() {
	m := g.mio
	if m.status == "frage" {
		fertig := len(m.dabei()) > 0
		for _, t := range m.dabei() {
			fertig = fertig && t.fest
		}
		if fertig || time.Now().After(m.bis) {
			g.mioAufloesen()
		}
		return
	}
	if g.set.Auto && time.Now().After(m.bis) {
		g.mioWeiter()
	}
}

func (g *Game) mioWeiter() {
	m := g.mio
	switch {
	case m.status == "frage":
		g.mioAufloesen()
	case m.letzte:
		g.mioEnde()
	default:
		g.mioNeueFrage()
	}
}

func (g *Game) mioEnde() {
	m := g.mio
	if !m.letzte {
		m.letzte, m.sieger = true, m.dabei()
	}
	g.werte()
	g.verbuche()
	d := time.Duration(0)
	if g.set.Auto {
		d = 14 * time.Second
	}
	g.wechsel("reveal", d)
}

// punkte: 100 je geschaffter Frage, 500 für den Sieg, 1000 extra für die Million.
func (m *Mio) punkte() map[int]int {
	o := map[int]int{}
	sieg := map[*mioTeam]bool{}
	for _, t := range m.sieger {
		sieg[t] = t.geschafft > 0
	}
	for _, t := range m.teams {
		p := 100 * t.geschafft
		if sieg[t] {
			p += 500
		}
		if t.geschafft == len(m.fragen) {
			p += 1000
		}
		for _, id := range t.ids {
			o[id] = p
		}
	}
	return o
}

func (m *Mio) team(id int) *mioTeam {
	for _, t := range m.teams {
		for _, x := range t.ids {
			if x == id {
				return t
			}
		}
	}
	return nil
}

func (g *Game) mioPublikumDa() bool {
	for _, p := range g.players {
		if t := g.mio.team(p.ID); da(p) && (t == nil || t.raus > 0) {
			return true
		}
	}
	return false
}

func (g *Game) mioZug(p *Player, art string, v int) string {
	m := g.mio
	if m.status != "frage" {
		return "Zu spät"
	}
	t := m.team(p.ID)
	if t == nil || t.raus > 0 {
		if art == "wahl" && v >= 0 && v < 4 {
			m.publikum[p.ID] = v
			return ""
		}
		return "Du bist im Publikum."
	}
	if t.fest {
		return "Eure Antwort ist schon eingeloggt."
	}
	switch art {
	case "wahl":
		if v < 0 || v >= len(m.fragen[m.stufe-1].opts) {
			return "Ungültige Antwort"
		}
		for _, x := range t.halb {
			if x == v {
				return "Diese Antwort ist gestrichen."
			}
		}
		t.wahl, t.von = v, p.Name
	case "fest":
		if t.wahl < 0 {
			return "Such dir erst eine Antwort aus."
		}
		t.fest = true
	case "halb":
		if t.halbWeg {
			return "Der Fifty-fifty-Joker ist schon weg."
		}
		f := m.fragen[m.stufe-1]
		bleibt := -1
		for _, i := range mrand.Perm(len(f.opts)) {
			if i != f.richtig {
				if bleibt < 0 {
					bleibt = i
				} else {
					t.halb = append(t.halb, i)
				}
			}
		}
		t.halbWeg = true
		for _, x := range t.halb {
			if x == t.wahl {
				t.wahl, t.von = -1, ""
			}
		}
	case "publikum":
		if t.pubWeg {
			return "Der Publikumsjoker ist schon weg."
		}
		if !g.mioPublikumDa() {
			return "Noch ist niemand im Publikum."
		}
		t.pubWeg, t.pubAn = true, true
	default:
		return "Unbekannt"
	}
	return ""
}

func (g *Game) mioTeams() []M {
	m := g.mio
	l := []M{}
	pu := m.punkte()
	for _, t := range m.teams {
		e := M{"raus": t.raus, "fest": t.fest, "geschafft": t.geschafft, "ids": t.ids, "punkte": pu[t.ids[0]]}
		name, bild := "", ""
		for _, id := range t.ids {
			if p := g.byID(id); p != nil {
				if name != "" {
					name += " & "
				}
				name += p.Name
				bild += p.Emoji
			}
		}
		e["name"], e["emoji"] = name, bild
		if m.status == "aufl" && (t.raus == 0 || t.raus == m.stufe) {
			e["wahl"] = t.wahl
		}
		l = append(l, e)
	}
	return l
}

// mioInfo sehen alle: keine Joker, keine Antworten vor der Auflösung.
func (g *Game) mioInfo() M {
	m := g.mio
	f := m.fragen[m.stufe-1]
	now := time.Now()
	if g.paused {
		now = g.pausedAt
	}
	o := M{"q": f.q, "opts": f.opts, "stufe": m.stufe, "summen": mioSummen, "status": m.status, "bis": max(0, m.bis.Sub(now).Milliseconds()),
		"teams": g.mioTeams(), "noch": len(m.dabei()), "letzte": m.letzte, "team": g.set.Team}
	if m.status == "aufl" {
		o["richtig"] = f.richtig
	}
	if g.phase == "reveal" {
		s := []string{}
		for _, t := range m.sieger {
			for _, id := range t.ids {
				if p := g.byID(id); p != nil && t.geschafft > 0 {
					s = append(s, p.Name)
				}
			}
		}
		o["sieger"] = s
	}
	return o
}

func (g *Game) mioMein(id int) M {
	m := g.mio
	t := m.team(id)
	if t == nil || t.raus > 0 {
		o := M{"publikum": true, "warda": t != nil, "gerade": t != nil && t.raus == m.stufe}
		if v, ok := m.publikum[id]; ok {
			o["wahl"] = v
		}
		if t != nil {
			o["geschafft"] = t.geschafft
		}
		return o
	}
	pa := ""
	for _, x := range t.ids {
		if p := g.byID(x); x != id && p != nil {
			if pa != "" {
				pa += " und "
			}
			pa += p.Name
		}
	}
	o := M{"wahl": t.wahl, "von": t.von, "fest": t.fest, "halb": t.halb, "halbda": !t.halbWeg, "pubda": !t.pubWeg, "pubgeht": g.mioPublikumDa(), "partner": pa}
	if t.pubAn {
		st := []int{0, 0, 0, 0}
		for _, v := range m.publikum {
			st[v]++
		}
		o["stimmen"] = st
	}
	return o
}

func (g *Game) mioRoute(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Token, Art string
		Step, V    int
		Stufe      int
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
	if g.phase != "mio" || in.Step != g.step || g.paused || in.Stufe != g.mio.stufe {
		fehler(w, 409, "Zu spät")
		return
	}
	if e := g.mioZug(p, in.Art, in.V); e != "" {
		fehler(w, 400, e)
		return
	}
	antwort(w, M{"ok": true})
}
