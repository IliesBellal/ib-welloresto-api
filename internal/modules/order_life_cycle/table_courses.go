package order_life_cycle

// Suites des lignes ajoutées à la note d'une table par ScanNOrder
// (docs/commande-a-table.md §4). Aucune suite existante n'est renumérotée :
// les suites envoyées forment toujours le début de la liste.

import "sort"

// TableCourse : suite existante d'une note et étapes de ses lignes.
type TableCourse struct {
	Course int
	Fired  bool
	Steps  []int
}

// TableCoursePlan : placement des lignes ajoutées.
type TableCoursePlan struct {
	// Lines : suite de chaque ligne ajoutée (même ordre que les étapes
	// reçues), nil = hors suite (part tout de suite).
	Lines []*int
	// NewCourses : suites créées par l'ajout, dans l'ordre.
	NewCourses []int
	// FireNow : suite créée à envoyer tout de suite (0 = aucune).
	FireNow int
}

type courseSlot struct {
	course int
	steps  map[int]bool
}

func (s *courseSlot) minStep() (int, bool) {
	min, ok := 0, false
	for st := range s.steps {
		if !ok || st < min {
			min, ok = st, true
		}
	}
	return min, ok
}

// PlaceTableCourses place les lignes ajoutées (étape de catégorie de chaque
// ligne, nil = sans étape) parmi les suites existantes de la note. Étapes
// traitées dans l'ordre croissant :
//  1. une suite en attente contient l'étape → la ligne la rejoint ;
//  2. une suite en attente (ou créée par cet ajout) a une étape plus petite :
//     la première suite en attente d'étape plus grande, sinon une nouvelle
//     suite à la fin ;
//  3. sinon : sans aucune suite en attente, nouvelle suite à la fin envoyée
//     tout de suite ; avec des suites en attente (toutes plus tardives), la
//     ligne part hors suite.
//
// Note sans suite : S1 tout de suite, suivantes à la fin, comme
// AssignCoursesFromSteps.
func PlaceTableCourses(existing []TableCourse, steps []*int) TableCoursePlan {
	maxCourse := 0
	pendingExisting := 0
	slots := make([]*courseSlot, 0, len(existing))
	sorted := append([]TableCourse(nil), existing...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Course < sorted[j].Course })
	for _, c := range sorted {
		if c.Course > maxCourse {
			maxCourse = c.Course
		}
		if c.Fired {
			continue
		}
		pendingExisting++
		slot := &courseSlot{course: c.Course, steps: map[int]bool{}}
		for _, st := range c.Steps {
			if st > 0 {
				slot.steps[st] = true
			}
		}
		slots = append(slots, slot)
	}

	distinct := map[int]bool{}
	for _, s := range steps {
		if s != nil && *s > 0 {
			distinct[*s] = true
		}
	}
	ordered := make([]int, 0, len(distinct))
	for s := range distinct {
		ordered = append(ordered, s)
	}
	sort.Ints(ordered)

	plan := TableCoursePlan{Lines: make([]*int, len(steps))}
	courseOfStep := map[int]int{}

	for _, s := range ordered {
		// 1. Une suite en attente (ou créée ici) porte déjà l'étape.
		if c, ok := slotWithStep(slots, s); ok {
			courseOfStep[s] = c
			continue
		}

		hasLower := false
		for _, slot := range slots {
			if min, ok := slot.minStep(); ok && min < s {
				hasLower = true
				break
			}
		}

		if hasLower {
			// 2. Jamais servie avant ce qui la précède.
			joined := false
			for _, slot := range slots {
				if min, ok := slot.minStep(); ok && min > s {
					courseOfStep[s] = slot.course
					joined = true
					break
				}
			}
			if !joined {
				maxCourse++
				slots = append(slots, &courseSlot{course: maxCourse, steps: map[int]bool{s: true}})
				plan.NewCourses = append(plan.NewCourses, maxCourse)
				courseOfStep[s] = maxCourse
			}
			continue
		}

		// 3. Rien en attente avant elle.
		if pendingExisting == 0 && plan.FireNow == 0 {
			maxCourse++
			slots = append(slots, &courseSlot{course: maxCourse, steps: map[int]bool{s: true}})
			plan.NewCourses = append(plan.NewCourses, maxCourse)
			plan.FireNow = maxCourse
			courseOfStep[s] = maxCourse
		}
		// Sinon hors suite : part tout de suite.
	}

	for i, s := range steps {
		if s == nil || *s <= 0 {
			continue
		}
		if c, ok := courseOfStep[*s]; ok {
			course := c
			plan.Lines[i] = &course
		}
	}
	return plan
}

func slotWithStep(slots []*courseSlot, step int) (int, bool) {
	for _, slot := range slots {
		if slot.steps[step] {
			return slot.course, true
		}
	}
	return 0, false
}
