package domain

import "time"

// ErrPresenceNotEvent is the legacy ForbiddenOperationException raised when a
// student marks presence on a notice outside the "evento" category.
var ErrPresenceNotEvent = &ForbiddenError{Message: "Presence can only be marked for 'evento' notices"}

// NoticeWithPresence is an event notice and whether the student attended it.
type NoticeWithPresence struct {
	Notice   Notice
	Attended bool
}

// AlunoStats are the student dashboard figures.
type AlunoStats struct {
	EventsAttended int64
	DaysOnPlatform int64
}

// DaysOnPlatform counts whole days from firstLogin to now (Java
// ChronoUnit.DAYS.between: truncated toward zero). A user who never logged in
// has zero days.
func DaysOnPlatform(firstLogin *time.Time, now time.Time) int64 {
	if firstLogin == nil {
		return 0
	}
	return int64(now.Sub(*firstLogin) / (24 * time.Hour))
}
