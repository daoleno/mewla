package phonedata

// Windows has no time zone files Go can read, and "today" is the phone's day.
import _ "time/tzdata"
