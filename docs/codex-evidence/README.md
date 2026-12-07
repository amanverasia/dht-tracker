# Codex Evidence Pack

DHT Tracker is Aman Verasia’s solo entry for the GeeksforGeeks × OpenAI 1-Month Build Challenge. Workshop date: November 21, 2026. This log started December 7, 2026.

The existing [Estudely DHT Observatory](https://dht.esdy.cc/) informed the problem. Its live service predates this entry. The lookup engine, synthetic scenarios, interface, tests, and shipping workflow are being written in this public repository for the challenge. The live tab uses the Observatory’s existing public embed.

## Understand

- **Task.** Inspect the existing Observatory and determine what could run independently of its Oracle crawler. Identify an interaction that explains a lookup rather than duplicating the production dashboard.
- **Codex.** GPT‑6.2‑Sol, high reasoning effort, in T3 Code. Read the private local checkout for architectural context, checked the existing public endpoint, and extracted deliverables and rubric from the organizer’s screenshots.
- **Decision.** The new lab must work with the production origin offline. The optional Live Observatory tab may use the existing host after the visitor opens it.
- **Result.** A public repo with commit history and `AGENTS.md`, this evidence pack, and an independently runnable build. The rubric describes eight stages, beginning with Understand and ending with Automate. The middle headings below will record the activities performed. The organizer’s exact stage names have yet to be verified.
