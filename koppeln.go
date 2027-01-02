package main

// Fernseher freischalten: Er zeigt einen Code, die Spielleitung bestätigt ihn am Handy.

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	mrand "math/rand"
	"net/http"
	"strings"
	"time"
)

type tvCode struct {
	code string
	zu   time.Time // zuletzt gefragt
	frei bool
}

// tvPass bleibt über Neustarts gleich, damit ein freigeschalteter Fernseher freigeschaltet bleibt.
func (g *Game) tvPass() string {
	h := hmac.New(sha256.New, []byte(g.pin))
	h.Write([]byte("fernseher"))
	return hex.EncodeToString(h.Sum(nil))
}

func handy(ua string) bool {
	u := strings.ToLower(ua)
	for _, x := range []string{"tv", "tizen", "web0s", "webos", "bravia", "crkey", "aft", "playstation", "xbox"} {
		if strings.Contains(u, x) {
			return false
		}
	}
	return strings.Contains(u, "mobi") || strings.Contains(u, "iphone") || strings.Contains(u, "ipad")
}

func (g *Game) tvCodeRoute(w http.ResponseWriter, r *http.Request) {
	var in struct{ ID string }
	if !lies(w, r, &in) {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.pin == "" {
		fehler(w, 400, "Hier nicht nötig")
		return
	}
	for id, c := range g.tvCodes {
		if time.Since(c.zu) > 40*time.Second {
			delete(g.tvCodes, id)
		}
	}
	c := g.tvCodes[in.ID]
	if c == nil {
		if len(g.tvCodes) >= 100 {
			fehler(w, 429, "Gerade warten zu viele Fernseher. Bitte gleich nochmal versuchen.")
			return
		}
		c = &tvCode{}
		for c.code == "" {
			c.code = fmt.Sprintf("%04d", 1000+mrand.Intn(9000))
			for _, o := range g.tvCodes {
				if o.code == c.code {
					c.code = ""
					break
				}
			}
		}
		in.ID = zufall()
		g.tvCodes[in.ID] = c
	}
	c.zu = time.Now()
	if c.frei {
		delete(g.tvCodes, in.ID)
		antwort(w, M{"key": g.key, "pass": g.tvPass()})
		return
	}
	antwort(w, M{"id": in.ID, "code": c.code, "adresse": g.extern})
}

func (g *Game) tvFreigeben(code string) string {
	for _, c := range g.tvCodes {
		if c.code == strings.TrimSpace(code) && time.Since(c.zu) < 40*time.Second {
			c.frei = true
			return ""
		}
	}
	return "Diesen Code zeigt gerade kein Fernseher an."
}
