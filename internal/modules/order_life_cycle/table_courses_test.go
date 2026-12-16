package order_life_cycle

import (
	"reflect"
	"testing"
)

func TestPlaceTableCourses(t *testing.T) {
	fired := func(c int, steps ...int) TableCourse { return TableCourse{Course: c, Fired: true, Steps: steps} }
	pending := func(c int, steps ...int) TableCourse { return TableCourse{Course: c, Steps: steps} }

	tests := []struct {
		name     string
		existing []TableCourse
		steps    []*int
		want     []int // 0 = hors suite
		newC     []int
		fireNow  int
	}{
		{
			name:  "note neuve : comme AssignCoursesFromSteps",
			steps: []*int{ip(1), ip(2), nil, ip(3), ip(1)},
			want:  []int{1, 2, 0, 3, 1}, newC: []int{1, 2, 3}, fireNow: 1,
		},
		{
			name:  "note neuve, étapes absentes",
			steps: []*int{ip(2), ip(4)},
			want:  []int{1, 2}, newC: []int{1, 2}, fireNow: 1,
		},
		{
			name:     "dessert commandé plus tard, rien en attente : part tout de suite",
			existing: []TableCourse{fired(1, 1), fired(2, 2)},
			steps:    []*int{ip(3)},
			want:     []int{3}, newC: []int{3}, fireNow: 3,
		},
		{
			name:     "arrivée tardive : entrée tout de suite, plat au délai",
			existing: []TableCourse{fired(1, 1), fired(2, 2)},
			steps:    []*int{ip(2), ip(1)},
			want:     []int{4, 3}, newC: []int{3, 4}, fireNow: 3,
		},
		{
			name:     "deuxième plat pendant que les plats attendent : rejoint",
			existing: []TableCourse{fired(1, 1), pending(2, 2)},
			steps:    []*int{ip(2)},
			want:     []int{2},
		},
		{
			name:     "dessert pendant que les plats attendent : nouvelle suite à la fin",
			existing: []TableCourse{fired(1, 1), pending(2, 2)},
			steps:    []*int{ip(3)},
			want:     []int{3}, newC: []int{3},
		},
		{
			name:     "entrée pendant que les plats attendent : hors suite, le plat garde son heure",
			existing: []TableCourse{fired(1, 1), pending(2, 2)},
			steps:    []*int{ip(1)},
			want:     []int{0},
		},
		{
			name:     "fromage entre plats et desserts en attente : rejoint les desserts",
			existing: []TableCourse{fired(1, 1), pending(2, 2), pending(3, 4)},
			steps:    []*int{ip(3)},
			want:     []int{3},
		},
		{
			name:     "entrée + plat pendant que les plats attendent",
			existing: []TableCourse{fired(1, 1), pending(2, 2)},
			steps:    []*int{ip(1), ip(2)},
			want:     []int{0, 2},
		},
		{
			name:     "suite en attente sans étape : jamais de suite envoyée derrière elle",
			existing: []TableCourse{fired(1, 1), pending(2)},
			steps:    []*int{ip(1)},
			want:     []int{0},
		},
		{
			name:     "boissons seules",
			existing: []TableCourse{fired(1, 1)},
			steps:    []*int{nil, nil},
			want:     []int{0, 0},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			plan := PlaceTableCourses(tt.existing, tt.steps)
			if got := coursesString(plan.Lines); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("lines = %v, want %v", got, tt.want)
			}
			if !reflect.DeepEqual(plan.NewCourses, tt.newC) {
				t.Errorf("new courses = %v, want %v", plan.NewCourses, tt.newC)
			}
			if plan.FireNow != tt.fireNow {
				t.Errorf("fire now = %d, want %d", plan.FireNow, tt.fireNow)
			}
		})
	}
}
