# Compatibility records

One file per proof, named `<surface>-<platform>.json`, in the schema `crosslens.compat.harness/1`
or `crosslens.compat.api/1`. The evidence each record names is stored under
`compat/evidence/<surface>-<platform>/`. The build recomputes every digest, re-runs the scoring
tool on the stored report and rejects a record without an independent evidence reviewer. A record
never stores a status: the status in the README table and in `crosslens doctor` is derived.
