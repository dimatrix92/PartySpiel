package main

import "math"

// Augenmaß „Wo liegt …?“: Koordinaten der Städte und Ausschnitt der Karte (Umriss: Natural Earth, gemeinfrei).
type Stadt struct {
	Name     string
	Lat, Lon float64
}

const (
	karteLon0, karteLon1 = 5.7, 15.2
	karteLat0, karteLat1 = 47.15, 55.15
)

var staedte = []Stadt{{"Hamburg", 53.551, 9.993}, {"München", 48.137, 11.575}, {"Köln", 50.933, 6.950}, {"Frankfurt am Main", 50.116, 8.684}, {"Stuttgart", 48.782, 9.177}, {"Dresden", 51.051, 13.738}, {"Leipzig", 51.340, 12.371}, {"Hannover", 52.371, 9.733}, {"Bremen", 53.076, 8.807}, {"Nürnberg", 49.454, 11.078}, {"Rostock", 54.089, 12.140}, {"Kiel", 54.321, 10.135}, {"Freiburg", 47.996, 7.852}, {"Erfurt", 50.979, 11.033}, {"Magdeburg", 52.128, 11.629}, {"Kassel", 51.317, 9.500}, {"Münster", 51.962, 7.626}, {"Aachen", 50.777, 6.083}, {"Saarbrücken", 49.233, 7.010}, {"Karlsruhe", 49.009, 8.404}, {"Mannheim", 49.489, 8.467}, {"Augsburg", 48.372, 10.899}, {"Regensburg", 49.015, 12.102}, {"Würzburg", 49.794, 9.951}, {"Ulm", 48.398, 9.992}, {"Passau", 48.566, 13.431}, {"Konstanz", 47.660, 9.176}, {"Trier", 49.756, 6.639}, {"Koblenz", 50.354, 7.579}, {"Bielefeld", 52.033, 8.533}, {"Dortmund", 51.515, 7.466}, {"Osnabrück", 52.273, 8.050}, {"Oldenburg", 53.141, 8.215}, {"Flensburg", 54.784, 9.440}, {"Lübeck", 53.869, 10.687}, {"Schwerin", 53.629, 11.413}, {"Stralsund", 54.309, 13.082}, {"Cottbus", 51.758, 14.329}, {"Chemnitz", 50.836, 12.929}, {"Jena", 50.929, 11.590}, {"Göttingen", 51.534, 9.932}, {"Braunschweig", 52.266, 10.527}, {"Wolfsburg", 52.425, 10.781}, {"Paderborn", 51.719, 8.754}, {"Siegen", 50.875, 8.024}, {"Cuxhaven", 53.868, 8.699}, {"Emden", 53.367, 7.208}, {"Görlitz", 51.155, 14.989}, {"Heidelberg", 49.408, 8.691}, {"Bamberg", 49.899, 10.901}, {"Bayreuth", 49.948, 11.579}, {"Potsdam", 52.399, 13.066}, {"Halle", 51.482, 11.979}, {"Fulda", 50.552, 9.675}, {"Garmisch-Partenkirchen", 47.492, 11.096}}

// kartenPunkt: Lage auf der Karte, jeweils 0 bis 1 von links oben.
func kartenPunkt(s Stadt) (float64, float64) {
	return (s.Lon - karteLon0) / (karteLon1 - karteLon0), (karteLat1 - s.Lat) / (karteLat1 - karteLat0)
}

func kartenKm(s Stadt, x, y float64) float64 {
	r := math.Pi / 180
	lon, lat := (karteLon0+x*(karteLon1-karteLon0))*r, (karteLat1-y*(karteLat1-karteLat0))*r
	a, b := s.Lat*r, s.Lon*r
	h := math.Pow(math.Sin((lat-a)/2), 2) + math.Cos(a)*math.Cos(lat)*math.Pow(math.Sin((lon-b)/2), 2)
	return 2 * 6371 * math.Asin(math.Sqrt(h))
}
