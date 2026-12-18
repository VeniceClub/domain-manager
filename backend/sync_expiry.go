package main

import "time"

// Calendar-date cutoff in the configured server timezone. Exactly one year
// ago is retained; only dates strictly earlier than that day are skipped.
// Clamp Feb 29 to Feb 28 when the prior year is not a leap year.
func syncExpiryCutoff(now time.Time, loc *time.Location) time.Time {
	if loc == nil {
		loc = time.UTC
	}
	local := now.In(loc)
	y, m, d := local.Date()
	last := time.Date(y-1, m+1, 0, 0, 0, 0, 0, loc).Day()
	if d > last {
		d = last
	}
	return time.Date(y-1, m, d, 0, 0, 0, 0, loc)
}

func expiredOverOneYear(expires *time.Time, cutoff time.Time) bool {
	return expires != nil && expires.Before(cutoff)
}
