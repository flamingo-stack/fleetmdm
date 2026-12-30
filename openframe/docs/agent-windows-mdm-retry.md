# Windows MDM enrollment retries

**Slug:** `OPENFRAME(agent-windows-mdm-retry)` · **Files:** `orbit/pkg/update/notifications.go`,
`orbit/pkg/update/openframe_windows_mdm_retry.go`

While Fleet asks a PC to enroll in Windows MDM, to unenroll or to migrate, orbit checks at every config poll (30 seconds)
whether to call Windows. Upstream limits only successful calls, to one an hour, so a failing call was repeated at every
poll, on every affected PC, for as long as it failed. An office with many PCs behind one IP can pass a per-IP rate limit
that way. The fork makes a failed call wait too, in every mode, not only with `--openframe-mode`.

- The wait after the first failure is about a minute. It doubles with each further failure and stops growing at the hour
  that also limits successful calls (`windowsMDMEnrollmentCommandFrequency`).
- Up to a third of each wait is taken off at random, so PCs that failed together do not retry together. At the limit a
  PC waits 40 to 60 minutes.
- Any error counts, also one that is not the server's. A 429 is one more failure: Windows makes the request, so orbit
  sees the status but no `Retry-After`.
- No active user session is not a failure: orbit makes no enroll call then
  ([agent-windows-mdm-session.md](agent-windows-mdm-session.md)).
- A success starts the waits over, and so does a restart of orbit, which keeps the count in memory.
- Enroll has its own count. Unenroll and migrate make the same call and share one.
- A Windows Server is not a failure: it is never tried again.
- The enrollment error goes to Fleet with a failed attempt ([windows-host-mdm.md](windows-host-mdm.md#enrollment-error)),
  so one that could not be sent waits for the next attempt.

Once the cause is fixed, a PC that has failed for hours can take up to an hour to enroll. Restarting orbit makes it try at
once.

The growth comes from upstream's `orbit/pkg/backoff`, which Fleet Desktop uses. Its own jitter is cut off at the limit,
hence the fork's.
