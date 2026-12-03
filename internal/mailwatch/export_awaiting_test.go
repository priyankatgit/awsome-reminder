package mailwatch

import "time"

// ChaseAt is chaseAt, for tests.
func ChaseAt(sent time.Time, days int, hours WorkHours) time.Time { return chaseAt(sent, days, hours) }
