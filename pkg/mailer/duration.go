package mailer

import (
	"fmt"
	"strings"
	"time"
)

// HumanizeDuration formats d as English text for people to read, e.g.
// "15 minutes", "1 hour" or "1 day, 2 hours and 30 minutes". It is rounded
// to whole seconds, and zero units are left out. Durations under one second
// (including zero and negative ones) return "less than a second".
func HumanizeDuration(d time.Duration) string {
	d = d.Round(time.Second)
	if d < time.Second {
		return "less than a second"
	}

	units := []struct {
		size time.Duration
		name string
	}{
		{24 * time.Hour, "day"},
		{time.Hour, "hour"},
		{time.Minute, "minute"},
		{time.Second, "second"},
	}

	var parts []string
	for _, u := range units {
		n := d / u.size
		if n == 0 {
			continue
		}
		d -= n * u.size

		name := u.name
		if n > 1 {
			name += "s"
		}
		parts = append(parts, fmt.Sprintf("%d %s", n, name))
	}

	if len(parts) == 1 {
		return parts[0]
	}
	return strings.Join(parts[:len(parts)-1], ", ") + " and " + parts[len(parts)-1]
}
