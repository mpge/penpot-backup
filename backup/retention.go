package backup

import (
	"fmt"
	"regexp"
	"sort"
	"time"
)

var archiveName = regexp.MustCompile(`^penpot-\d{8}T\d{6}Z\.tar\.gz(\.age)?$`)

const nameLayout = "penpot-20060102T150405Z"

// sidecars are stored next to each archive.
var sidecars = []string{".sha256", ".sig"}

func archiveTime(name string) (time.Time, error) {
	if !archiveName.MatchString(name) {
		return time.Time{}, fmt.Errorf("%q is not an archive name", name)
	}
	return time.Parse(nameLayout, name[:len(nameLayout)])
}

// expired returns the archives to delete so that the newest days remain.
//
// Each of those days keeps its first and last archive. Extra backups made in
// one day therefore cannot push out earlier days, or that day's first archive.
// Names from the future are never deleted and never count, so a wrong clock or
// a planted file cannot make the rest look old.
func expired(names []string, days int, now time.Time) []string {
	byDay := map[string][]string{}
	for _, name := range names {
		t, err := archiveTime(name)
		if err != nil || t.After(now.Add(24*time.Hour)) {
			continue
		}
		day := t.Format(time.DateOnly)
		byDay[day] = append(byDay[day], name)
	}
	order := make([]string, 0, len(byDay))
	for day := range byDay {
		order = append(order, day)
	}
	sort.Sort(sort.Reverse(sort.StringSlice(order)))
	var out []string
	for i, day := range order {
		list := byDay[day]
		sort.Strings(list)
		if i >= days {
			out = append(out, list...)
		} else if len(list) > 2 {
			out = append(out, list[1:len(list)-1]...)
		}
	}
	return out
}
