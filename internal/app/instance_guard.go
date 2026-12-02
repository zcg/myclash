package app

import "time"

// instanceLockWait bounds how long a launch waits for a previous instance to
// release the single-instance lock. A normal quit or relaunch takes well under
// a second; anything longer means the old process is stuck, and silently
// waiting forever is indistinguishable from a dead app.
const instanceLockWait = 8 * time.Second
