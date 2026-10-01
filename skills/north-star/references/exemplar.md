# Exemplar: a North Star (sdlc-old)

**Why this one:** dk named its shape as the one that worked (2026-09-30): one
sentence of purpose; measures that name a direction, not a number; rules, each
headed by the question an agent is facing when it needs the rule. It is a
decision document, not a description.

*Source: nug c7cb226a4fce, `<vault>/projects/dk/sdlc/NORTH_STAR.md`, approved
2026-09-26 (v4), frontmatter dropped and nothing else changed. It replaces
sdlc-old's `exemplars/discover/reference-exemplar-north-star.md` (chezmoi), whose
prose statement is the longer shape dk set aside.*

---

# SDLC — North Star

★ **SDLC provides the playbook and tools that enable agents to turn dk’s intent
into correct, high-performing software, sustaining intent and direction across
multiple sessions.**

### Measures of success: 

- value delivered per minutes and dollars;
- total agent and dk work time from task claim to clean merge decreases;
- an agent can start the right work from a cold start without dk restating context or direction;
- dk is asked only for decisions that actually require him;
- changes are high quality and do not need follow-up fixes;  

### Rules to guide decisions: 

1. **Is this fix done?** A fix is done when it prevents the failure class and should need no corrective follow-up. Spend effort in proportion to the risk.
    
2. **Should I ask dk?** Decide when the choice is reversible and supported by the facts, prior decisions, and dk's stated values. Ask dk when the choice is hard to undo or spends money; bring options, trade-offs, and a recommendation.
    
3. **Script, model, or dk?** Use the cheapest method that gives an equally good result: script before model, model before dk. The control model says which each question requires.
    
4. **Something went wrong. What do I change?** Change what allowed the failure. Prefer fixing the program, script, data, interface, or source instruction over adding a warning or rule about the symptom. Add new machinery only when the failure cannot be prevented at its cause; delete what the fix makes unnecessary.
    
5. **How do I write a spec, skill, prompt, or task?** Start with what good looks like and how to produce it. Define the target directly; do not approximate it by accumulating corrections to past failures.
