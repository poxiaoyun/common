package store

import (
	"slices"
	"testing"
	"time"
)

func TestSortByFuncAliases(t *testing.T) {
	type sortItem struct {
		name string
		at   time.Time
	}
	t1 := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	t2 := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	t3 := time.Date(2026, 1, 3, 0, 0, 0, 0, time.UTC)
	base := []sortItem{
		{name: "b", at: t2},
		{name: "c", at: t1},
		{name: "a", at: t2},
		{name: "d", at: t3},
	}
	getName := func(item sortItem) string { return item.name }
	getTime := func(item sortItem) time.Time { return item.at }

	nameAsc := []string{"a", "b", "c", "d"}
	nameDesc := []string{"d", "c", "b", "a"}
	timeAsc := []string{"c", "a", "b", "d"}
	timeDesc := []string{"d", "a", "b", "c"}

	tests := []struct {
		by   string
		want []string
	}{
		{by: "name", want: nameAsc},
		{by: "name+", want: nameAsc},
		{by: "metadata.name", want: nameAsc},
		{by: "metadata.name+", want: nameAsc},
		{by: "nameDesc", want: nameDesc},
		{by: "name-", want: nameDesc},
		{by: "metadata.name-", want: nameDesc},
		{by: "createTime", want: timeAsc},
		{by: "createTimeAsc", want: timeAsc},
		{by: "time", want: timeAsc},
		{by: "time+", want: timeAsc},
		{by: "creationTimestamp", want: timeAsc},
		{by: "creationTimestamp+", want: timeAsc},
		{by: "metadata.creationTimestamp", want: timeAsc},
		{by: "metadata.creationTimestamp+", want: timeAsc},
		{by: "createTimeDesc", want: timeDesc},
		{by: "creationTimestamp-", want: timeDesc},
		{by: "metadata.creationTimestamp-", want: timeDesc},
		{by: "time-", want: timeDesc},
		{by: "", want: timeDesc},
		{by: "unknown", want: nil},
	}
	for _, tt := range tests {
		name := tt.by
		if name == "" {
			name = "empty"
		}
		t.Run(name, func(t *testing.T) {
			cmp := SortByFunc(tt.by, getName, getTime)
			if tt.want == nil {
				if cmp != nil {
					t.Fatalf("SortByFunc(%q) != nil, want nil", tt.by)
				}
				return
			}
			if cmp == nil {
				t.Fatalf("SortByFunc(%q) == nil, want comparator", tt.by)
			}
			items := slices.Clone(base)
			slices.SortFunc(items, cmp)
			got := make([]string, len(items))
			for i, item := range items {
				got[i] = item.name
			}
			if !slices.Equal(got, tt.want) {
				t.Fatalf("SortByFunc(%q) order = %v, want %v", tt.by, got, tt.want)
			}
		})
	}
	t.Run("nil accessors", func(t *testing.T) {
		if SortByFunc[sortItem]("name+", nil, getTime) != nil {
			t.Fatal("expected nil comparator when getname is nil")
		}
		if SortByFunc[sortItem]("creationTimestamp+", getName, nil) != nil {
			t.Fatal("expected nil comparator when gettime is nil")
		}
	})
}
