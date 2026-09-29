# QA sandbox

`setup.sh` runs when a container is created and `maintenance.sh` runs when a
cached one is refreshed. Both install the tools in `.sandbox/bin/linux-amd64/`
(rebuilt with `make cross-amd64 FO_SRC=<fo checkout>`) and check them against
`project.conf`.

Done in the sandbox means `make check-local` is green. `make check` also runs
pack-drift, which needs gh auth.

`lib/` is the shared go-sandbox library, kept identical to the fleet copy. Its
activation banner mentions `snipe`, `make scan` and `make audit`. None of those
exist here.
