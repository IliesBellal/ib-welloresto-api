// Package tables : groupes de tables voisines et placement des réservations
// (lot E, docs/reservation-tables.md §4 et §5). Fonctions pures, sans base ni
// réseau : aucune entrée, même absurde (NaN, tailles négatives, listes
// vides), ne doit provoquer de panique.
package tables

import "math"

// point du plan (canvas virtuel 0-1000 du back-office, pas à l'échelle).
type point struct{ x, y float64 }

// quad : rectangle tourné, 4 sommets dans l'ordre.
type quad [4]point

func finite(values ...float64) bool {
	for _, v := range values {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return false
		}
	}
	return true
}

// rotatedRect : rectangle de centre (cx, cy), de taille w × h, tourné de
// angle degrés autour de son centre.
func rotatedRect(cx, cy, w, h, angle float64) quad {
	rad := angle * math.Pi / 180
	cos, sin := math.Cos(rad), math.Sin(rad)
	hw, hh := w/2, h/2
	corners := [4]point{{-hw, -hh}, {hw, -hh}, {hw, hh}, {-hw, hh}}
	var q quad
	for i, c := range corners {
		q[i] = point{cx + c.x*cos - c.y*sin, cy + c.x*sin + c.y*cos}
	}
	return q
}

func (q quad) center() point {
	return point{(q[0].x + q[2].x) / 2, (q[0].y + q[2].y) / 2}
}

// overlap : test des axes séparateurs (deux rectangles convexes).
func overlap(a, b quad) bool {
	for _, q := range []quad{a, b} {
		for i := 0; i < 4; i++ {
			p1, p2 := q[i], q[(i+1)%4]
			nx, ny := p2.y-p1.y, p1.x-p2.x
			if nx == 0 && ny == 0 {
				continue // rectangle dégénéré : arête nulle
			}
			minA, maxA := project(a, nx, ny)
			minB, maxB := project(b, nx, ny)
			if maxA < minB || maxB < minA {
				return false
			}
		}
	}
	return true
}

func project(q quad, nx, ny float64) (lo, hi float64) {
	lo, hi = math.Inf(1), math.Inf(-1)
	for _, p := range q {
		v := p.x*nx + p.y*ny
		lo, hi = math.Min(lo, v), math.Max(hi, v)
	}
	return lo, hi
}

// gap : écart entre deux rectangles tournés, 0 s'ils se chevauchent.
func gap(a, b quad) float64 {
	if overlap(a, b) {
		return 0
	}
	d := math.Inf(1)
	for i := 0; i < 4; i++ {
		for _, p := range a {
			d = math.Min(d, pointSegment(p, b[i], b[(i+1)%4]))
		}
		for _, p := range b {
			d = math.Min(d, pointSegment(p, a[i], a[(i+1)%4]))
		}
	}
	return d
}

func pointSegment(p, a, b point) float64 {
	dx, dy := b.x-a.x, b.y-a.y
	l2 := dx*dx + dy*dy
	if l2 == 0 {
		return math.Hypot(p.x-a.x, p.y-a.y)
	}
	t := ((p.x-a.x)*dx + (p.y-a.y)*dy) / l2
	t = math.Max(0, math.Min(1, t))
	return math.Hypot(p.x-(a.x+t*dx), p.y-(a.y+t*dy))
}

// segmentCrosses : le segment [a, b] touche le rectangle q (traverse une
// arête ou a une extrémité dedans).
func segmentCrosses(a, b point, q quad) bool {
	if inside(a, q) || inside(b, q) {
		return true
	}
	for i := 0; i < 4; i++ {
		if segmentsIntersect(a, b, q[i], q[(i+1)%4]) {
			return true
		}
	}
	return false
}

// inside : p dans le rectangle convexe q (bords compris).
func inside(p point, q quad) bool {
	sign := 0.0
	for i := 0; i < 4; i++ {
		c := cross(q[i], q[(i+1)%4], p)
		if c == 0 {
			continue
		}
		if sign == 0 {
			sign = c
		} else if (c > 0) != (sign > 0) {
			return false
		}
	}
	return true
}

func cross(o, a, b point) float64 {
	return (a.x-o.x)*(b.y-o.y) - (a.y-o.y)*(b.x-o.x)
}

func segmentsIntersect(p1, p2, p3, p4 point) bool {
	d1, d2 := cross(p3, p4, p1), cross(p3, p4, p2)
	d3, d4 := cross(p1, p2, p3), cross(p1, p2, p4)
	if ((d1 > 0 && d2 < 0) || (d1 < 0 && d2 > 0)) && ((d3 > 0 && d4 < 0) || (d3 < 0 && d4 > 0)) {
		return true
	}
	return (d1 == 0 && onSegment(p3, p4, p1)) || (d2 == 0 && onSegment(p3, p4, p2)) ||
		(d3 == 0 && onSegment(p1, p2, p3)) || (d4 == 0 && onSegment(p1, p2, p4))
}

func onSegment(a, b, p point) bool {
	return math.Min(a.x, b.x) <= p.x && p.x <= math.Max(a.x, b.x) &&
		math.Min(a.y, b.y) <= p.y && p.y <= math.Max(a.y, b.y)
}
