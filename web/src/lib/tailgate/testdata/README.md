# Tailgate role-status fixtures

`role_status_cases.json` is vendored verbatim from Tailgate commit `ca66b76`
(`internal/apps/testdata/`), the contract pin for the rest of the
integration. At `ca66b76` every snapshot carries `link`, and a new case
covers `started_at` 0 ("Not heard": "Not up" needs `started_at` ≠ 0 and
`as_of` ≠ 0). Each case is a full `tailgate-app-v1`
snapshot (apps.md §7) and the `{key, word}` Tailgate's own Board code
(`web/src/lib/rolestatus.ts` via `appsnap.ts`) gives the role numbered
`role_number`.

`../status.test.ts` runs every case through Nymeria's port
(`fromWire` → `statusFromView`). The same file is vendored for the Go side
in `internal/tailgate/testdata/`.

Do not edit it. When the contract changes, re-vendor it from the Tailgate
commit that changed it and update the commit above.
