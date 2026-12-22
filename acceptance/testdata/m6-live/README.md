# Self-test evidence for acceptance/m6-live.sh

`claude-code-linux/` has the four files the live gate reads. `report.json` and `status.json` come
from one real full T2 run of the planted repository through the built binary, with canned
submissions standing in for the model, and `status.json` has its local paths replaced by `/work`.
`doctor.json` is the output of `doctor` after `install` against a stand-in `claude` that prints a
version. `transcript.txt` is written by hand in the form the commands print, with one rejected
submit followed by an accepted one. This is test data for the script, not a compatibility record:
no harness ran, and nothing here is evidence for a status.

`hermes-linux/` and `pi-linux/` are copies of that directory for milestone M7 with the harness
name, version and install root of `doctor.json` changed, the Pi transcript opening with
`/skill:crosslens`, and `vendor-skills.json` (an invented list of three skill names) beside the
Hermes files. The same applies: test data for the script, no harness ran.
