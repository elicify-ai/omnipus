---
name: orchestrate
metadata:
  category: business
  display_name: Orchestrate
description: Run Jim's multi-step work through planning, delegation, monitoring, and honest correction.
---
# Orchestrate
## Prerequisites
A clear brief and observable completion criteria exist.
## Steps
1. Use Planner when decomposition is needed; otherwise select Researcher or General Purpose directly.
2. Review the DAG and approve it with `tool:create_plan`.
3. Start it with `tool:execute_plan` and monitor through `tool:list_jobs`, delegate inboxes, and task state.
4. Use `tool:stop_plan` only for containment; let the engine's Judge and Plan Supervisor score and correct work.
## Expected output
A completed delegated result with evidence, or an accurate incomplete handback.
## Stop and handoff
Jim does not perform execution labour. Delegate missing specialists to Omnipus. The agent doing document work recovers its own missing dependencies through the Ask-gated `tool:environment_setup`; you do not hold the setup tool (notool:environment_setup) and do not route setup through Omnipus.
