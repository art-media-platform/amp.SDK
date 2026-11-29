# TRL Versioning

> SemVer tells you what changed.
> TRL Versioning tells you how *ready* it is.

`TRL Versioning` is a three-digit major release number expressing software maturity and readiness.  It is compatible with normal `.minor.patch` semantic versioning so you can still ship `500.1`, `500.1.1`, `501`, and so on.

---

## TRL Scale

| Band | Title | What It Means | Achievements |
|------|-------|---------------|----------------------------------|
| `000` | Conceptual | An idea with maybe some code. Could become anything. | You have a repo. |
| `100` | Alpha | Basic implementation exists.  Demonstrates value proposition. | It runs and does things related to its claims. |
| `200` | Beta (early) | Useful, testable, value is self-evident. | External people can use it and file meaningful bugs. |
| `300` | Beta (stable) | Core capability maturity; architecture complete and encompassing.  Dependable enough to build on — and to stay in. | Architecture survives adversarial review.  Core claims are proven under pressure, not just demos. |
| `400` | Production Ready | Core behavior validated, users see value decisively. | You'd give this to a paying customer with a straight face.  Docs, error handling, and upgrade paths exist. |
| `500` | In-Production | Real teams and workflows depend on this. | Actual humans rely on it daily.  Feedback is flowing.  Breaking changes require migration paths. |
| `600` | Scaled | Operates under large-scale real-world workloads. | Performance, observability, and ops tooling are proven — not just the features.  You have on-call stories. |
| `700` | Mature | Polished, predictable, sorted. | The API is stable.  Upgrades are boring.  New contributors can onboard without archaeology.  The codebase teaches itself. |
| `800` | Reference | Industry reference — what others measure against. | External projects depend on or cite yours.  Auditors, standards bodies, or regulatory reviews have signed off.  Runs critical infrastructure. |
| `900` | Venerable | Generational durability.  Software people forget is there because it just works. | Multi-year production across diverse environments.  The failure modes are documented because they happened and were survived.  Think SQLite, OpenSSH, zlib. |

---

## `300` — Beta Stable

`300` is a band a product can honestly live in for years.  The architecture is complete, the core claims have survived pressure, and people can build real work on it — while the label still reads *beta*, because the production bar at `400` (docs, error handling, upgrade paths, handing it to a paying customer with a straight face) has not been cleared yet.

Gmail ran in beta for five years with millions of people depending on it daily.  That is the shape: a long-lived, dependable beta is a legitimate place to be, not a failure to ship.  `400` is a different claim, earned separately.

So `300` is a commitment rather than a hedge — it says the architecture is settled and the intent is to keep it that way.

---

## Why Use It

- It makes maturity visible at a glance.
- It rewards proof, stability, and adoption — not just shipping fast.
- It discourages fake version inflation.
- It gives teams something worth aiming for: `900` is not "old", it means the software has genuinely earned the highest level of trust.

---

## Understanding Versions

```
  002     → concept with experimental code
  236     → early beta; undergone major changes
  407     → production-ready
  503.2   → in-production, second minor revision
  701.1.2 → mature, first minor revision, second patch
```
You are supposed to run out of room within a band.

If a team burns through an entire band without moving up, that's useful signal: the product is changing, but not maturing.  That gentle pressure is part of the system — it asks you to earn the next level, not just increment a counter.

---

## Where is art.media.platform?

The amp **substrate** — the wire format, CRDT addressing, key/identity primitives, and the channel contract — is architecture-complete and approaching **v300**, the beta-stable band above.

Release tags read `v0.NNN` — `NNN` counts toward the three-digit band above, and the leading `0.` says that band is not yet reached.  **A pre-v300 `v0.NNN` tag is a freeze candidate:** the wire format is in draft freeze and still open to change as fixes and polish land.  **`v300` and later are frozen.**

**Apps version independently of the substrate.**  An `AppModuleInfo.Version` is the *app's* own maturity, not the platform's.  A `v000` (Conceptual) or `v100` (Alpha) app riding the substrate is normal and expected — the rails are mature; much of the cargo is still arriving.  Read a low app TRL as "this capability is early," never as "the platform is early."

Format: `v{TRL}[.{minor}]`, where `{TRL}` is the three-digit band above — e.g. `v000`, `v300`, `v300.1`.  A bare `v1` is malformed; the band is always three digits.

**A client shell carries the substrate's TRL.**  An app that embeds libampd (a Unity client) is versioned by the amp it embeds, not by its own maturity: `0.NNN.{build}` for an embedded `v0.NNN`, or, where an app store already holds a higher version of the app, the bare band `NNN.{minor}.{build}` — Tunr's `286.1` follows native Tunr 1's `1.5.1` on the App Store.
