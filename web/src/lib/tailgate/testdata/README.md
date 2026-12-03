# Tailgate role-status fixtures

`role_status_cases.json` is vendored verbatim from Tailgate commit `843e779`
(`internal/apps/testdata/`), unchanged at `bebb90f` (the contract pin for
the rest of the integration). Each case is a full `tailgate-app-v1`
snapshot (apps.md §7) and the `{key, word}` Tailgate's own Board code
(`web/src/lib/rolestatus.ts` via `appsnap.ts`) gives the role numbered
`role_number`.

`../status.test.ts` runs every case through Nymeria's port
(`fromWire` → `statusFromView`). The same file is vendored for the Go side
in `internal/tailgate/testdata/`.

Do not edit it. When the contract changes, re-vendor it from the Tailgate
commit that changed it and update the commit above.
