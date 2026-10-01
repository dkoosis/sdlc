*Source: CxOne 2.1 `CxCheck_NonFunctionalRequirement` (Construx, 2002-11-05), from dk's Drive copy (`CxCheck_NonFunctionalRequirement.pdf`) by way of nug 4412a8e1e61a (nugbase `projects/dk/sdlc/playbooks/plan/checklist-nfr.md`), forked 2026-09-30. Items dropped: NFR-1 and NFR-19 (pointers to other CxOne checks), NFR-16 and NFR-17 (localization, look and feel: none of our software has them yet).*

# Checklist: non-functional requirements

Run it once per epic when writing Implementation Decisions. An answer that holds for the whole project belongs in the project's spec.

General
- [ ] NFR-2 Stated in a specific and measurable form (10 s, not "fast").

Reliability
- [ ] NFR-3 Reliability (MTBF) specified.
- [ ] NFR-4 Availability (up time) specified.
- [ ] NFR-5 Serviceability (MTTR) specified.
- [ ] NFR-6 Robustness specified: what it does on bad input, lost network, a dependency down.

Performance
- [ ] NFR-7 Response time or latency specified.
- [ ] NFR-8 Throughput specified.
- [ ] NFR-9 Data volume specified: input, stored, output.
- [ ] NFR-10 Peak or short-term load specified.

Hazard, safety, security
- [ ] NFR-11 Security specified: secrets, tokens, who may run it.
- [ ] NFR-12 Safety specified: what must never happen (a money path, a destructive git op).

Configurations
- [ ] NFR-13 Supported configurations specified: OS, shell, versions of bd, gh, go.
- [ ] NFR-14 Compatibility specified: backwards, and with the other tools it calls.

Usability
- [ ] NFR-15 Usability specified: for the agent as operator and for dk.

Operational
- [ ] NFR-18 Operational constraints specified: headless, offline, disconnected laptop, token cost.
