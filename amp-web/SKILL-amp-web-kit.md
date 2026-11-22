# SKILL: AMP Web Kit

> **What this document is:** Instructions for an AI coding agent (Claude Code, Cursor, Replit Agent, etc.) — and a contract for human web developers — to build web applications that persist data through the art.media.platform (amp) vault infrastructure. Drop this file into any web project. Generated code uses the `@art-media-platform/web` library to talk to `app.www`, the unified HTTP service inside `ampd`.

> **What amp is (30-second version):** amp is a decentralized storage and communication protocol where data is signed, replicated across independent nodes ("vaults"), and encrypted where it is sealed — on a private planet, your host seals the member content you write through this SDK (`SECURITY-amp-web-kit.md`). Every host is a full peer — an app on an embedded/local vault works offline (§14.1); **this web client is cloud-only** and needs its operated node reachable (§14.2). Your web app is a disposable UI layer; amp is the durable substrate underneath.

---

## 0. Read This First (AI agents especially)

**You are building a web client. amp is already running as a service. You will
not build, run, compile, embed, or `go build` any server.** If you catch yourself
cloning amp.planet / amp.SDK, writing Go, running `make`, or "standing up a node,"
stop — wrong path. Your whole footprint is one TypeScript package + HTTPS calls.

- **Your dependency** is the SDK bundle: `npm install ./amp-web-kit` (a `file:`
  dependency). The bare-name `npm install @art-media-platform/web` from the public
  registry is **not** available during beta — it lands when the SDK publishes at
  **v400**. We're pre-v400 today, so install the versioned bundle locally.
- **Your server already exists.** You connect over HTTPS to an `ampd` node that a
  **node operator runs for you** — you do not run, build, or host one. Your node
  operator supplies its URL; this document writes it **`https://{your-node}`**. (`:5193`,
  seen elsewhere in this doc, is only the local-dev default; an operated node is
  plain TLS on 443.) Where your node and planet come from:
  [`docs/get-a-backend.md`](docs/get-a-backend.md).
- **First goal — one round-trip:** log in → write one item → read it back (~20
  lines, below). If that round-trips, you're talking to the vault and the rest of
  this document is detail.
- **Hello-world needs no invite; *joining a federation* does.** Wallet login
  already binds you to a private planet you can write to immediately (the
  round-trip below). But registering your planets / names into a federation — and
  being discoverable across orgs — **requires membership in it**, which is what
  joining with your invite grants (§4.7). Prove the pipe with a Tx first, then
  join Federation Alpha with the invite.

### Zero to first Tx

```ts
import { AmpWebClient } from '@art-media-platform/web';

const client = new AmpWebClient({
  vaultUrl:  'https://{your-node}',       // the operated node (NOT one you run)
  planetTag: '<handed to you>',
});

// Log in. Wallet (SIWE) auto-provisions a private home planet — no node-operator setup.
// connectWallet / signWithWallet are YOUR wallet glue (EIP-1193), not SDK calls —
// the full EIP-6963 + personal_sign version is in §5.1; the inline comments show it.
const addr      = await connectWallet();                   // (await window.ethereum.request({ method: 'eth_requestAccounts' }))[0]
const challenge = await client.getWalletChallenge(addr);
const signature = await signWithWallet(challenge.Message); // window.ethereum.request({ method: 'personal_sign', params: [challenge.Message, addr] })
const member    = await client.login({ Scheme: 'wallet', Address: addr, Signature: signature, Nonce: challenge.Nonce });

// Write your first transaction, then read it straight back.
const itemID   = await client.create('hello', 'world', { msg: 'hi' });
const { data } = await client.query<{ msg: string }>('hello', 'world', { itemID });
console.log(data[0].msg);     // 'hi' — round-tripped through a real journal.  query flattens
                              // the item's Value to the top level, beside _ItemID/_FromID/… meta.
```

No Go, no node, no genesis ceremony — just a client and HTTPS.

The constructor `planetTag` rides every call, so this round-trip targets the handed planet. A `403` on the write means your member isn't on that planet (yet): construct with `planetTag: ''` to work against your own auto-provisioned home planet, or join with the deploy's invite (§4.7) first. A wrong planet fails **loudly** — it never silently lands your data elsewhere.

| Do | Don't |
|---|---|
| `npm install ./amp-web-kit` (the bundle) | `git clone` / `go build` amp.planet or amp.SDK |
| construct `AmpWebClient` at the operated `vaultUrl` | run / compile / embed `ampd`, or stand up a node |
| `login` → `create` / `query` / `subscribe` / `upload` | reimplement tag canonization (use `resolveTag`, §5.8) |
| build your React UI + cards (§8) | raw-`fetch` `/api/v1/*` (always go through the SDK) |

---

## 1. Scope of This Contract

This SKILL is the contract a web app codes against. It has one consumer and one server:

- **Server:** `app.www`, an amp app inside `ampd`, owning HTTP port 5193 (the local-dev default; an operated node terminates TLS on 443 — §0). The wire shape (REST verbs, WebSocket event format, auth model) is the contract.
- **Reference client:** `@art-media-platform/web`, a TypeScript package that wraps the wire shape with React hooks. Other languages reach the wire directly.

The SKILL describes:
1. The wire shape — what `app.www` accepts and returns.
2. The `@art-media-platform/web` API — the React-level abstraction over the wire.
3. The data-model conventions — channel/attr layout, item IDs, blobs, sealed secrets.
4. The WebRect bridge — how a single HTML **card** can run inside a Unity 3D Pane or a desktop browser without changing.

A **flagship consumer** anchors the contract: **Maplable**, an offline-first 3D mapping toolset whose `ProjectSyncService` adapter swaps from local PHP/MySQL to amp as a one-line constructor change. Maplable's channel/attr layout (`projects/snapshot`, `users/profile`, etc.) is the worked example throughout. Maplable is a **stand-in for any web client** consuming this SDK — nothing here is Maplable-specific.

**Reference docs.**

| Item | What It Is | When You Need It |
|---|---|---|
| **This SKILL** | AI-agent instructions, API reference, data model conventions, WebRect bridge IDL | Always |
| **`@art-media-platform/web`** (the client package in this bundle) | TypeScript reference client — React hooks, sealed-box helpers, cross-planet address helper | At `npm install` time |
| **`webapi/webapi.types.go`** (canonical source: `amp.SDK/amp/webapi`) | The wire contract verbatim — Go structs + JSON tags for every `/api/v1/*` shape. Mirror these field names one-to-one in any language. | Implementing a non-TS client |
| **[`SECURITY-amp-web-kit.md`](SECURITY-amp-web-kit.md)** | The security model a consumer relies on — encryption, identity, what a vault can and cannot see | Auditing security claims |

---

## 2. How to Use This SKILL

**AI Agent rules.** You are writing a **web client** against an `ampd` node that a node operator already runs — never building, running, or embedding a server (§0). When generating or modifying code for a web project that uses amp:

1. **All data operations** go through `@art-media-platform/web` (never raw `fetch` to `/api/v1/*`).
2. **File uploads** go through `useAmpUpload()`.
3. **Real-time subscriptions** are built into `useAmpQuery()`.
4. **Auth** uses `useAmpAuth()`.
5. **User-supplied secrets** (BYOK API keys, auth tokens) are sealed client-side via `client.seal()` BEFORE any `upsert` — never stored in plaintext channel items.
6. **Cards** (HTML running inside a Unity WebRect Pane or a 2D drawer) speak to amp via `window.amp` — see §8. A card is the detail view of a single item, opened on activation; lists are rendered natively by the host, not as 300 cards in 300 WebViews.
7. **Public-readable content** lives on a separate planet operating in public mode — see §6.
8. **Hard delete vs withdraw** are distinct verbs — see §7.

---

## 3. Setup

### Install

**Beta (pre-v400)** — distributed as the AMP Web Kit bundle, not yet on npm. Get it from your amp contact (or build it from an `amp.SDK` checkout: `AMP_WEB_OUT=<dir> amp-web/pack.sh`), unzip it **inside your project directory**, and install the local package:

```bash
npm install ./amp-web-kit
```

```json
{ "dependencies": { "@art-media-platform/web": "file:./amp-web-kit" } }
```

Publishing to npm as `@art-media-platform/web` lands at v400 — until then, install the versioned bundle locally (above). Keep the bundle **inside** the project: npm links a path dependency as a symlink, and from an outside directory the bundle's `@noble/*` runtime deps don't resolve through the link. The bundle ships **no `node_modules`**: `npm install ./amp-web-kit` fetches the three `@noble/*` runtime deps from the registry at install time (network required once). Two entries: the root `@art-media-platform/web` is **React-free** (`AmpWebClient`, the codecs, `parseUID`, `std`/`safe` — imports without React, from a bundler or a Node harness alike); React apps import `<AmpProvider>` and the hooks from `@art-media-platform/web/react`, where `react` (>= 18) is the peer dependency — add it explicitly if your package manager does not install it. Symptoms + fixes: [`docs/install-troubleshooting.md`](docs/install-troubleshooting.md).

### Provider Configuration

`vaultUrl` is the HTTPS address of an `ampd` node that a **node operator runs for you** — you never run, build, or host one (§0).  Your node operator supplies it (`https://{your-node}`).

```tsx
import { AmpWebClient } from '@art-media-platform/web';
import { AmpProvider } from '@art-media-platform/web/react';

const client = new AmpWebClient({
  vaultUrl: import.meta.env.VITE_AMP_VAULT_URL,    // operated node — e.g. https://{your-node}
  planetTag: import.meta.env.VITE_AMP_PLANET_TAG,  // the planet your app reads/writes
});
// planetTag is the client's default planet: it rides every REST call unless a
// per-call planetTag overrides it (§4.2/§4.3).  The server remains sole
// authority on what the tag resolves to and whether the session may touch it.

export default function App() {
  return (
    <AmpProvider client={client}>
      <Router />
    </AmpProvider>
  );
}
```

### Environment Variables

```env
VITE_AMP_VAULT_URL=https://{your-node}   # the operated node (:5193 is only the local-dev default)
VITE_AMP_PLANET_TAG=my-planet-tag

# When reading anonymous shares, point at the share planet:
VITE_AMP_PUBLIC_SHARE_PLANET_TAG=my-planet-tag-shares
```

**Server-side prerequisite for share planets.** `VITE_AMP_PUBLIC_SHARE_PLANET_TAG` resolves anonymously only once the node operator founds a public planet and registers it host-side (`amp planet found <name> --rest --public`, §6.4). Where that registration is stored is on the node operator's side and substrate-native (§10) — not your concern. Without it, anonymous reads against the planet tag fall through to the standard Bearer gate.

---

## 4. Wire Shape — the Contract

`app.www` listens on port 5193 (the local-dev default; an operated node terminates TLS on 443). Every endpoint accepts `Authorization: Bearer <session-token>`, except where noted. CORS is set by the node operator per allowed web origin (§10). The server emits `Content-Type: application/json; charset=utf-8` on JSON responses.

### 4.1 Authentication

```
GET  /api/v1/login/challenge?address=<0x…>    (anonymous; ?did=<uri> for the did scheme)
  Response: { Nonce: string, Message: string, ExpiresAt?: number }   // WalletChallenge

POST /api/v1/login
  Body: LoginCredentials
  Response: { SessionToken: string, ExpiresAt: number, Member: AmpIdentity }

POST /api/v1/logout
  Header: Authorization: Bearer <token>

GET  /api/v1/session
  Header: Authorization: Bearer <token>
  Response: { Member: AmpIdentity, ExpiresAt: number }

GET  /api/v1/me
  Header: Authorization: Bearer <token>
  Response: AmpIdentity

POST /api/v1/session/revoke
  Header: Authorization: Bearer <token>   (no body)
  Response: { MemberID: string, Dropped: number }
```

The challenge response is the TS `WalletChallenge` shape (`types.ts`); SDK:
`client.getWalletChallenge(address)` / `client.getDIDChallenge(did)`. It is
the one login-family shape not yet mirrored in `webapi/webapi.types.go` or the
golden fixtures — a non-TS client codes to the shape above.

SDK: `client.fetchSession()` wraps `GET /session` (returns `AmpSession`) and
`client.me()` wraps `GET /me`; both throw `AmpError(401)` when no session is
bound. The client persists the session on login and rehydrates it across page
reloads — see §5.1 (Session persistence) and SECURITY (Session persistence)
for the storage exposure.

`client.signOutEverywhere()` wraps `POST /session/revoke` — **Sign out
everywhere** (§13.1): every web session of the caller's identity on this node
ends, the calling session included, and the client drops its local session; a
fresh login is required afterward. Native sessions and memberships are
untouched. `Dropped` counts the live sessions ended in-process; a token held
elsewhere fails at its next request.

`LoginCredentials` is a discriminated union.  Keys are PascalCase like every
wire field; the `Scheme` *values* stay lowercase (the server dispatches on
them verbatim):

```typescript
type LoginCredentials =
  | { Scheme: 'email';      Email: string; Password: string }
  | { Scheme: 'memberToken'; MemberToken: string }
  | { Scheme: 'yubikey';    ChallengeResponse: string }
  | { Scheme: 'wallet';     Address: string; Signature: string; Nonce: string }
  | { Scheme: 'did';        DID: string; Signature: string; Nonce: string };
```

The unified `/api/v1/login` is **shipped**: `wallet`, `email`, `did`, and `memberToken` are fully wired and Bearer-issuing — `memberToken` is the challenge-less SSO scheme (present `signed(memberID‖ts)`, verified against the member's seated `MemberEpoch.SigningKey`), **live on a host-bridged node** and returning `501` only on the in-memory dev backend (§14.7) (AD-app-www §3.3). `yubikey` still parses cleanly and returns HTTP 501 with `Code: "Unsupported"` until it lands — SDK clients can lock the contract today, and it flips on without any wire-shape change.  Non-2xx responses throw a typed `AmpError` carrying the wire `Code` (surfaced as `AmpError.code`, e.g. `AmpErrorCode.Unsupported`) plus the HTTP `status`, so a client can dispatch on the code and treat a not-yet-wired scheme as a no-op. (Method errors are the exception: a `405` rides `Code: "BadRequest"`, so branch on `AmpError.status` to tell a wrong method from a malformed body.) Two 501 codes, distinct meanings: `Unsupported` = this HOST doesn't offer the feature (yubikey scheme, a node with no email credential store) — hide the affordance; `Unimplemented` = this BACKEND TIER can't perform it (the in-memory dev backend answering an invite/memberToken call that needs the host-bridged backend, §14.7) — the call works against a production node. The cookie-bound path at `/api/v1/login/wallet/{challenge,verify,session,logout}` serves browser flows that prefer per-step cookie handling; both paths share one session store.

**DID scheme (W3C DID 1.0 — login only).** `did` proves control of the key a DID URI names: fetch a challenge with `?did=<uri>`, sign it, and submit `{ Scheme: 'did', DID, Signature, Nonce }`.  Shipped methods: **`did:key`** (Ed25519) and **`did:pkh:eip155`** (Ethereum wallet).  A `did:pkh:eip155:*:0x…` login folds to the *same* MemberID as a `wallet` login over that address (`eth:lc(addr)`) — two URI spellings of one key, one member.  A DID whose method/curve isn't wired yet (e.g. `did:key` P-256/secp256k1, `did:pkh:solana`, `did:web`) returns the same 501 `Unsupported`.  This is DID-Auth — Verifiable Credentials (issuer-signed claims) are out of scope.

**Email scheme additionally exposes recovery, claim, and admin-issue endpoints:**

```
POST /api/v1/login/email/recover     (anonymous; returns 202 uniformly)          → client.recoverEmail(email)
POST /api/v1/login/email/redeem      (anonymous; consumes code, mints session)   → client.resetPassword({ token, newPassword })
POST /api/v1/account/claim           (anonymous; activation token → first pwd)   → client.claimAccount({ email, token, newPassword })
POST /api/v1/admin/credentials/email/issue   (node-operator Bearer; admin-gated signup — Node-only AmpAdminClient, §12)
```

`recoverEmail` emails a single-use recovery code and always resolves on the
uniform 202 — the emailed code is the only existence side-channel.
`resetPassword` consumes it, swaps the password, and installs the minted session
(it doubles as a login; no follow-up `login()`).  `claimAccount` is the
account-claim flow (AD-app-forums §8.4): an email-bound activation token admits
a member with **no prior credential**, sets the first password, binds
email↔MemberID, and installs the session; a replayed link on an
already-claimed account is a 409 `Conflict` — route to sign-in / recovery.
On a host with no email credential store these throw `AmpError` code
`Unsupported` (501): hide the email form and offer wallet login — never
dead-end the user.

MemberID for the email scheme = `tag.NameFrom("email:lc(addr)").ID` — mirror of the wallet path's `tag.NameFrom("eth:lc(addr)").ID` rule.  Failure modes (unknown email, wrong password) return a single 401 envelope with timing-uniform KDF cost so the response carries no existence oracle.  Bulk email (campaigns, white-label outreach) routes through `app.email`'s queue channel.

```typescript
interface AmpIdentity {
  ID: string;                  // member tag.UID, base32
  DisplayName?: string;        // optional on the wire (Go omitempty)
  Email?: string;
  PlanetID: string;            // planet tag.UID, base32
  Kind?: string;               // tag.UID resolving to a LawMemberKind_*. Default: Person.
  Address?: string;            // 0x-prefixed; present for wallet-scheme members
}
```

### 4.2 Items (CRDT Read)

```
GET  /api/v1/channels/{channel}/attrs/{attr}/items
     ?after=<itemID>&limit=<n>&planetTag=<canonic|UID>
     Response: { Items: Item[], HasMore: boolean, Next?: string }

GET  /api/v1/channels/{channel}/attrs/{attr}/items/{itemID}
     ?planetTag=<canonic|UID>
     Response: Item

GET  /api/v1/channels/{channel}/attrs/{attr}/items/{itemID}/edits
     ?planetTag=<canonic|UID>
     Response: EditChainResponse { Original?: Item, Edits: EditEntry[] }
```

The `/edits` chain is an item's full audit history — every edit in commit
order (the original Add first), each entry carrying `EditID` / `CommitTx` /
`Author` / `CommittedAt` / `Op` (+ `Withdraw` on withdraw entries).  Shapes
and golden fixtures: `webapi/webapi.types.go` (`EditEntry`,
`EditChainResponse`) + `webapi/testdata/edits.json`.  No client method yet —
raw-fetch it per §12 until a wrapper lands.

URL query params (`?after=`, `?limit=`, `?planetTag=`) stay lowerCamelCase —
they are URL params, not JSON body fields.

`channel` and `attr` in the URL path can be either canonic names (`projects`, `labels`) or pre-resolved base32 UIDs — the server parses through `tag.Parse` so both forms work. On the wire, an absent `planetTag` resolves to the session's bound planet. Through the SDK, the client sends its constructor `planetTag` on every call by default; a per-call `planetTag` (e.g. `query(ch, attr, { planetTag })`) overrides it for that call — the cross-planet read (§5.7), anonymous against a registered share planet (§6.4). Either way the server is sole authority: a tag the session can't touch fails the epoch/ACC gates.

Encoded path characters are supported: the server splits the raw path and percent-decodes each `channel`/`attr`/`itemID` segment after the split, so an encoded `/` (`%2F`), `#` (`%23`), or `?` (`%3F`) lands in segment content and routes to the name it spells (`shares%2Flink` → attr `shares/link`) — web parity with the native attr space, which admits `/` in names. A malformed percent-encoding is refused with `400 BadRequest`. Dot-separated names (`shares.link`) remain a style option, not a requirement.

```typescript
interface Item {
  _ItemID:    string;           // tag.UID, base32
  _EditID:    string;           // latest edit's tag.UID
  _FromID:    string;           // author member ID (only present if reader has access)
  _UpdatedAt: string;           // ISO-8601 — derived from item's tag.UID
  Value:      any;              // the application payload
  _Withdrawn?: WithdrawNote;    // present if a Withdraw cites this item — see §7
  _Address?:  Address;          // the item's cell (packed node, attr, item) — an amp.blob.BlobRef item's is a resolve Cell (§4.4)
}
```

`_UpdatedAt` is `tag.UID`-ordered, not strictly clock-monotonic across hosts. Two writers on different hosts may produce items with identical `_UpdatedAt` strings; LWW tiebreak is by lexicographic compare of `_ItemID`. The list endpoint returns items sorted by `_ItemID` (tag.UID byte order); paginate with `?after=<last-itemID>`.

Cross-planet reads ride the same path with `?planetTag=<other-planet>`; the server resolves the canonic name via `tag.Parse` (decodes base32 UIDs verbatim instead of re-hashing them).

### 4.3 Items (CRDT Write — TxMsg-shaped, batchable)

`POST /api/v1/tx` is the canonical write endpoint. **One request = one TxMsg = one atomic transaction carrying N ops.** A debounced save of 10 entity edits is one TxMsg with 10 ops, not 10 TxMsgs. The single-op verbs below are convenience sugar that compile to a one-op TxMsg.

```
POST   /api/v1/tx
       Body: { Ops: TxOp[], PlanetTag?: string, InvokeURL?: string }   // InvokeURL → verb-RPC (below)
       Response: { TxID, Results: Array<{ ItemID, EditID }> }

TxOp =                                                          // Kind values stay lowercase
  | { Kind: 'create',   Channel, Attr, Value, ItemID? }
  | { Kind: 'upsert',   Channel, Attr, ItemID, Value }
  | { Kind: 'remove',   Channel, Attr, ItemID }
  | { Kind: 'withdraw', Channel, Attr, ItemID, Withdraw: WithdrawNote }   // see §7

POST   /api/v1/channels/{channel}/attrs/{attr}/items                       ─ sugar: tx with one create op
PUT    /api/v1/channels/{channel}/attrs/{attr}/items/{itemID}              ─ sugar: tx with one upsert op
DELETE /api/v1/channels/{channel}/attrs/{attr}/items/{itemID}              ─ sugar: tx with one remove op
POST   /api/v1/channels/{channel}/attrs/{attr}/items/{itemID}/withdraw     ─ sugar: tx with one withdraw op
```

`planetTag` on the canonical `/api/v1/tx` endpoint, and the `?planetTag=<...>` query param on the sugar verbs, target a planet other than the session default — the same way the read endpoints work. The SDK fills it with the constructor `planetTag` by default; `tx(ops, planetTag)` / `invoke(verbURL, ops, planetTag)` override per call.

**Atomicity contract.** All ops in a single `POST /api/v1/tx` ride one TxMsg under one encryption context. Batches that span encryption domains (a planet-public op alongside a private-channel op, or two different private channels) are rejected; split into separate `tx` calls.

**WebSocket fan-out.** A 10-op tx produces 10 `update`/`delete`/`withdraw` WebSocket events on the consumer side — one per op. Subscribers receive item events; they don't need to know about transaction boundaries.

**Tombstone semantics.** `remove` writes a tombstone, not a wipe; bytes survive in the journal bound by retention. `withdraw` is the parallel signed signal — see §7.

**Idempotency & retries.** `upsert` / `remove` / `withdraw` are keyed by a caller-supplied `ItemID`, so replaying one (e.g. after a network timeout that swallowed the `TxResponse`) is safe — same key, last-write-wins. A `create` *without* an explicit `ItemID` mints a fresh item on every call, so a blind retry duplicates; supply a deterministic `ItemID` (§5.8) to make `create` idempotent too. The `create()` sugar takes no `ItemID` — an idempotent create rides `tx([{ Kind: 'create', Channel, Attr, ItemID, Value }])` (or `upsert`, when overwrite semantics fit).

**Verb-RPC — routing a batch to an app handler.** Set `InvokeURL` on `POST /api/v1/tx` to `"amp://~/{app}/{verb}"` (e.g. `amp://~/forums/post`) to route the whole batch to an app's verb handler instead of the default cabinet commit. The host delivers the ops to the named verb's `StartPin` as RPC arguments via the host-internal `TxCommitFlags_Invoke` submit flag — **not journaled as planet state** — carrying the session member as the tx `FromID`; the app authors any durable writes itself (the forums app signs them with its host writer session), recording the invoking member as author. **One batch = one verb**; an empty `InvokeURL` is a normal cabinet commit. This is the write path for a channel a member holds only `Access_ReadOnly` on — the verb, not a direct op, is how the mutation lands. SDK: `client.invoke(verbURL, ops, planetTag?)`, or `invoke` from `useAmpMutation()` (§5.3). (AD-app-forums §3.4.) The call answers when the verb ends: 200 with the batch's `TxID` once it completes, 400 `TxRejected` carrying the verb's own refusal when it refuses. A verb's answer frame (a report, a read, a sealed invite) is not returned by this endpoint: a successful `invite/policy/admit` answers 200 without its report, so read the result from the planet afterwards (`/api/v1/invite/list`), or mint invites with `/api/v1/invite/issue`, which returns the sealed invite. A verb that needs a co-sign challenge round (a founder whose key the node holds pub-only) is not available here: the call answers 200 and the operation never completes — use the native client. A call still unanswered at the node's commit bound (10 s, counted from when the node submits the batch, after your session's login) answers 400 `commit timed out`, and its effect may still land. The node refuses, by the resolved app whatever alias spells it, the verbs that are native or node-operator acts: `home` `planet/remove`, `name` `defaults`, every `blob` verb (blobs read through media resolve, §4.4) and every `codex` verb (import and export) — 400 `TxRejected`, the refusal in the message.

### 4.4 Media Upload

```
POST   /api/v1/upload
       Content-Type: multipart/form-data
       Fields: file (required), planetTag (optional; default = your home)
               channel + attr — where the node writes the blob's BlobRef
               cell: attr = "amp.blob.BlobRef" places it on channel's node;
               any other or empty attr places it on your uploads node (the
               default, below).  metadata — reserved, dropped.
       Response: 201 UploadResponse = amp.Tag (UID + URI + ContentTypeRaw +
                 I/Units=Bytes) + Cell, the BlobRef cell the node wrote (a
                 packed Address) — PERSIST it with the BlobRef.
                 An empty file uploads (I = 0).
       Per-request body cap (node default 256 MiB), ADVERTISED on every
       upload-door response as X-Amp-Upload-Max-Bytes; a body past it is
       refused 413 PayloadTooLarge — beyond it, the chunk door.
       507 CapReached: the planet's storage cap refused the upload before
       any byte landed (the node reserves your declared bytes first); no
       retry helps until the operator raises the cap.  404 NotFound: the
       node holds no planet by that planetTag; 403 Forbidden: a planet you
       have not joined, public included, or a cell aimed at another
       member's uploads node (both before any byte is stored), or an
       upload whose cell the planet refuses for permission (its bytes stay
       stored, unnamed); 400 BadRequest: a planetTag that does not parse,
       or a channel under uploads/ (no name spells an uploads node, below);
       400 TxRejected "admission pending": your join on that planet is
       Pending (before any byte is stored) — it lifts once a founder
       admits you (§4.7), and POST /api/v1/tx answers the same;
       503 NotReady: the node cannot store yet (after Retry-After).
       The chunk door answers the same on the chunk that names the planet.

POST   /api/v1/upload/chunk
       Content-Type: multipart/form-data — one chunk per request, each inside
       the advertised cap; the assembled upload is bounded by the planet's
       storage cap, reserved chunk by chunk (507 CapReached on the chunk
       that crosses it; the upload is dropped)
       Fields: uploadID (client-chosen, ≤128 bytes; namespaced per session),
               index (0-based, strictly sequential — one chunk in flight; an
               out-of-order or duplicate index is refused 409 and the upload
               stays at its expected index), file (the chunk bytes),
               complete=1 on the final chunk (its file-part filename names the
               blob; ContentType inferred from the extension), planetTag
               (on EVERY chunk: the first names the planet the spill is
               reserved on, the final names the blob's), channel + attr
               (the final chunk's pair places the cell, as on /upload; the
               node judges each chunk's own pair before that chunk is
               stored, so send both on EVERY chunk: a cell aimed at another
               member's uploads node is then refused 403 on the first chunk
               and the upload dropped)
       Response: 200 { uploadID, index, received } per chunk (received =
                 cumulative bytes); 201 UploadResponse on complete — the
                 same shape /upload returns.  An upload idle for an hour is
                 swept by the node's upload sweeper (every five minutes,
                 traffic or not); a spill orphaned by a node restart is
                 reaped at boot.

GET    /api/v1/uploads/node?planetTag=<tag>&member=<UID>
       Response: 200 UploadsNodeResponse { PlanetID, MemberID, Node } — Node
                 is that member's uploads node on the planet, a base32 UID
                 to use as a channel.  planetTag omitted = your home; member
                 omitted = the identity your session authors as on the
                 planet.  A call naming both needs no Bearer; one leaving
                 either out answers 401 without a session.
       400 BadRequest: a member that is not a base32 UID, or a planetTag
       that names no planet.

POST   /api/v1/media/resolve
       Body: { PlanetTag?, Blob: amp.Tag, Cell? }
       Response: amp.Tag (with URI filled by the host's asset publisher)

GET    /www/{UID}.{ext}?t=<media token>
       Response: media stream with Range support, conditional GET, cache headers.
       The token (a member resolve's URI carries it) is the only credential the
       media plane checks — no Bearer, no cookie; a public-planet resolve answers
       a bare /www/{UID}.{ext}.  Without a valid token a gated asset answers 404.
```

```typescript
// BlobRef mirrors the amp.Tag the server returns (the substrate's universal
// address+meta carrier).  PascalCase keys, base32 UID — one identifier set:
interface BlobRef {
  UID: string;             // blob content hash (leading 16 bytes), base32
  URI?: string;            // server-populated stream URL (/www/{UID}.{ext}?t=…) — opaque, carry verbatim
  ContentTypeRaw?: string; // MIME type (empty ⇒ text/plain); the wire key is
                           // ContentTypeRaw — amp.Tag's raw content-type field
  I?: number;              // plaintext byte length (when Units = Bytes)
  Units?: number;
  Cell?: Address;          // the BlobRef cell the upload wrote — persist it; resolveMedia sends it by default
}
```

**Caller-carries-the-Tag.** The cabinet (channel item that surfaced the BlobRef) is the source of truth for blob metadata.  When you need to render a blob in `<img>`/`<video>`, send the blob's `amp.Tag` (read from the cabinet) to `POST /api/v1/media/resolve`; the host's asset publisher maps it to a streamable `/www/{UID}.{ext}?t=<media token>` URL (`{ext}` = the Tag's MIME subtype; the token binds the URL to the blob, your session and its generation for the token lifetime — one hour by default — and is the credential `/www/` checks).  The publisher is in-memory — repeated resolves inside a token lifetime answer the same URL, vault outage / restart / cross-vault read all just republish on demand.  No cold-store window for filenames or ContentType; no persistent publisher state to migrate.

**A sealed blob resolves by its BlobRef cell.**  Every upload writes the blob's full `amp.BlobRef` into an `Attr.BlobRef` cell (`amp.blob.BlobRef`, keyed by the asset's UID) — on your own uploads node by default, or on your `channel`'s node when you upload with `attr: 'amp.blob.BlobRef'` — and answers that cell's packed `Address` as `Cell`.  A blob the native client or the CLI uploaded is recorded the same way on the item's channel node: list `(channel, 'amp.blob.BlobRef')` and each item's `_Address` is its cell, the `cell` argument below.  `resolveMedia(blob)` sends the BlobRef's own `Cell`; pass `resolveMedia(blob, planetTag, cell)` (or `useAmpMedia(blob, planetTag, cell)`) to name another.  The node reads the cell under your session's keys and completes the ref from it — so a sealed blob resolves on any node holding the cell, not only the node that sealed it — bytes not yet on that node are fetched when the URL is read (a 503 + `Retry-After` while none can arrive).  `Attr.BlobRef` is the only cell the node accepts, the ref it holds must name your blob, and where the node holds the bytes the ref must agree with them (its epoch, plaintext hash and length): any other cell refuses (404); a malformed `Cell` (not 3–5 packed UIDs) is a 400.  Without a cell, only a planet-public blob resolves (Tag-only, on any node holding it); a sealed blob's Tag alone refuses on every node, the one that sealed it included — persist `Cell` with the `BlobRef`.

**Your uploads node.**  The default node is per member and per planet, and only the node derives its address: ask `GET /api/v1/uploads/node` (`client.uploadsNode(planetTag?, member?)`, which keeps each answer while the session stands) and use the `Node` it answers as a channel.  With no `member` the answer is for the identity your session authors as on that planet — on your home and on planets you founded, `/api/v1/me`'s `ID`; on a planet you joined by invite, the `MemberID` the accept answered (§4.7) — so there is nothing to persist per planet.  List `(Node, 'amp.blob.BlobRef')` on that planet for your web uploads there, each item's `_Address` its cell.  No channel name spells the node: any channel under `uploads/` (`uploads/<member>` included) answers 400 `BadRequest` on the item verbs, `POST /api/v1/tx` and the upload doors, the message naming the verb.  The node is yours to write: beside you only the planet's founders write there (a founder's delete of an upload cell is a takedown, and the blob that cell named is then reclaimed), and every other member reads.  A write or delete on another member's uploads node through `POST /api/v1/tx` or the item verbs answers 403 `Forbidden`; an upload aimed there (`attr: 'amp.blob.BlobRef'` with that node as `channel`) answers 403 before any byte is stored.  Reads are open as on any channel: member UIDs are planet-public, so a co-member can ask for your node and list it (name, size, type), and on a registered share planet (§6.4) the uploads nodes stay listable to anonymous readers by design.

After upload, write a regular item that references the blob (typically `await upsert(channel, attr, blobRef.UID, { blobRef, ... })` — `blobRef` whole, `Cell` included) — the upload endpoint stores the bytes and writes the `BlobRef` cell; your item is the application record that points at them.  Keep that item off the cell's own address: under `attr: 'amp.blob.BlobRef'` the cell is `(channel, amp.blob.BlobRef, asset UID)`, and a planet-public blob's asset UID is its `UID`, so an item written there replaces the cell.  Anything else you want kept (caption, tags, attribution) goes in the item value: the `metadata` form field is reserved and dropped server-side.

**The SDK picks the door.** `upload(file, channel, opts)` sends a file that fits in one chunk as a single `/upload` POST and streams a larger one through `/upload/chunk` — sequential chunks of `UploadOpts.chunkSize` (default `DefaultUploadChunkBytes`, 32 MiB) under one fresh `uploadID`, the final chunk sealing the assembly. `chunked: true | false` forces either door. Both return the same `BlobRef`; `onProgress` ticks once per chunk ack with the server-acknowledged percent, then 100 on the sealing response. **The server sizes the chunks.** The client never mirrors the node's per-request cap: it reads `X-Amp-Upload-Max-Bytes` from every upload-door response (refusals included) and clamps its chunk size to cap − `UploadChunkHeadroomBytes` (the multipart envelope's share). A chunk past a cap the client has not yet seen is refused 413 — the refusal touched no server state — and the same index is re-sent under the cap, the rest of the file re-chunked; a single `/upload` past the cap falls to the chunk door the same way (unless `chunked: false` pinned it). `planetTag`, `channel` and `attr` ride every chunk. Any other refused chunk throws the typed `AmpError` (409 `Conflict`, 404 `NotFound`, 403 `Forbidden`, 507 `CapReached`, 401 drops the session) and the client sends nothing further — v1 has no resume: retry the whole `upload()`.

The `URI` in the upload response is a live stream URL, **host-instance-scoped** (the publisher is in-memory, §above): usable immediately, but re-resolve via `/media/resolve` on later reads or from another host rather than persisting it.

Encrypted blobs are decrypted on demand by `app.www` using the session's epoch key store; the served bytes are plaintext over the (TLS-protected) wire to the client. Blobs up to 32 MiB (the default threshold) are cached decrypted on the host's disk (evictable); larger ones decrypt per read without a plaintext copy — except a blob whose reference lacks its content hash, which decrypts whole into a temporary file at any size. Uploads also pass through the host's disk as plaintext: a large upload is buffered in a temporary file until it is sealed. Temporary files are removed when the read or upload ends; a crash can leave one behind.

### 4.5 WebSocket Subscriptions

```
WS  /ws?token=<sessionToken>
```

Frame format (JSON):

```json
// Client → Server  (Type values stay lowercase)
{"Type": "subscribe",   "Channel": "<id>", "Attr": "<id>"}
{"Type": "unsubscribe", "Channel": "<id>", "Attr": "<id>"}

// Server → Client
{"Type": "update", "Channel": "<id>", "Attr": "<id>",
 "ItemID": "<id>", "Value": {...},
 "EditID": "<id>", "FromID": "<id>", "UpdatedAt": "..."}
{"Type": "delete",  "Channel": "<id>", "Attr": "<id>", "ItemID": "<id>",
 "EditID": "<id>", "FromID": "<id>"}
{"Type": "withdraw","Channel": "<id>", "Attr": "<id>", "ItemID": "<id>",
 "EditID": "<id>", "FromID": "<id>",
 "Withdraw": {                         // WithdrawNote sub-object
   "Reason": "<WithdrawReason>", "Rationale": "...",
   "Subject": "<base32 UID>",                         // omitted when subject == FromID
   "Delegation": "<base32 Address>"                   // omitted when subject == FromID
 }
}
{"Type": "error",   "Channel": "<id>", "Attr": "<id>", "Error": "<reason>"}   // rejected subscribe / bad frame
```

`FromID` is always the TxMsg signer (the member who authored the op). On a `withdraw` frame, `Withdraw.Subject` names whose consent is being withdrawn — equal to `FromID` in the common case (signer is the subject), distinct when an authorized delegate (Memorial, GDPR delegation) speaks on the subject's behalf. `Withdraw.Delegation` is a base32-packed `amp.Address` citing the record proving that authority. `Subject`/`WithdrawnBy` are plain base32 UID strings. See §7.

Subscriptions are per-`(channel, attr)` and deliver every item event on that attr. To scope subscribe by item, partition the data into per-scope attrs at write time (e.g., `widgets/instance.{memberID}` rather than `widgets/instance` filtered by ownerID).

Subscriptions bind the **session's planet**: the subscribe frame carries no planet field, so neither the client's constructor `planetTag` nor a per-call tag scopes a WebSocket subscription. Reading another planet (§5.7) is REST-only today — refetch to observe its changes (`useAmpQuery` therefore does not subscribe when its per-call `planetTag` differs from the client default).

Event frames echo the subscribe frame's `Channel`/`Attr` strings **verbatim**, and the SDK keys its subscriber fan-out on that literal string — a canonic name and its base32 UID are two *different* subscriptions that never match each other's frames. Pick one form per `(channel, attr)` and use it consistently.

**Reconnect loses the gap.** The SDK auto-reconnects a dropped WS (3s backoff) and re-subscribes, but frames pushed during the outage are gone — there is no server-side resume cursor. On re-open the client synthesizes a `{ type: 'reconnect' }` `SubscriptionEvent` to every subscriber; `useAmpQuery` responds by refetching, so its cache re-syncs automatically. A direct `client.subscribe()` consumer must refetch on that event itself.

A subscribe the server rejects (no access to the channel/attr, or a malformed key) returns a `{Type:"error", Channel, Attr, Error}` frame on that `(channel, attr)`; the SDK surfaces it as a `{type:'error'}` `SubscriptionEvent` (and `useAmpQuery` sets its `error`) instead of silently never delivering. An error frame is protocol-level, not telemetry.

The server NEVER pushes telemetry frames (failed-login, rate-limit, audit) over the consumer WebSocket. SecurityEvent telemetry is local-only by design.

### 4.6 Planet & federation name resolution (NameService)

> **Three "resolve" verbs — keep them straight.** `/api/v1/tag/resolve` (§5.8) canonizes a *name string* to a `tag.UID` — a pure hash, anonymous, reveals nothing that exists. The NameService `resolve` below maps a registered *FQDN* (`spaces.example.com`) to the *planet* that serves it. The cross-planet `resolve(address)` (§9, lands M5) follows a packed `amp.Address` to one record. Same English word, three layers — don't wire them to the same code path.

NameService is amp's federation directory: it answers "which planet is `spaces.example.com`, and where is its vault dialable?". **`resolve` is anonymous** — it answers a single exact FQDN off the host's federation resolver, so a fresh install or a deep-link source can dial + pin a named planet before it has any session. **`search` and `federation/peers` require `Authorization: Bearer`** — ranked enumeration is Bearer-gated, so a session walks only the federations it is a member of (see Posture).

```
POST /api/v1/resolve                         (anonymous — no Bearer)
     Body: { FQDN }                          → ResolveResponse   (404 if the host's federation resolver has no record)
POST /api/v1/search                          (Bearer)
     Body: { Query, Limit? }                 → { Matches: SearchMatch[] }   (ranked, best-effort)
GET  /api/v1/federation/peers?federation=<base32-UID>   (Bearer)
                                             → { Peers: FederationPeerEntry[] }
```

All four shapes are package exports (`ResolveResponse`, `VaultEndpoint`, `SearchMatch`, `FederationPeerEntry`, plus the `TrustState` union), bound as typed client methods — never raw-fetch these:

```typescript
const res: ResolveResponse = await client.resolve('spaces.example.com');
// AmpError 404 'NotFound' = no federation names that FQDN.
// res.VaultAddrs[].Address is BASE64 transport bytes (Go []byte), not a base32 UID.

const matches: SearchMatch[] = await client.search('plan', 10);        // Bearer; Limit optional
const peers: FederationPeerEntry[] = await client.federationPeers(fedUID); // Bearer; base32 federation UID REQUIRED (400 without)
```

React: `useAmpResolve(fqdn)` wraps the anonymous resolve for deep-link landings — `{ resolution, loading, error }`, where `resolution === null` with no error means no federation names that FQDN (a 404 is an answer, not a failure). The golden fixtures (`webapi/testdata/vault.json`) pin all four shapes on both the Go and TS sides.

**Never silently follow a non-`Verified` record.** A record is `Verified` only when the answering federation matches the planet's own `Brand` back-edge (the planet consents to being named there). `Refuted` flags a third party claiming a name the planet never authorized; `Unchecked` means the back-edge wasn't confirmed. When `Ambiguous` is set or `TrustState != 'Verified'`, surface it and let the user choose — do not auto-follow.

**Posture — `resolve` is anonymous; bulk discovery is gated.** `resolve` answers one exact FQDN off the host's federation resolver with no Bearer, returning that planet's `VaultAddrs` in full so any caller can dial it. FQDN keys are low-entropy and dictionary-reversible, so a private namespace's privacy comes from federation **unreachability** (not a member → can't reach the federation that names it), never from key secrecy. What *is* gated is enumeration:
- **`search` is best-effort discovery over the federations your session is a member of — Bearer-only, not a scrape endpoint.** Ranked enumeration is the scraping surface, so a session walks only the federations it is a member of. Don't build features that depend on bulk-enumerating the namespace.
- **You don't need NameService to run a single deploy.** Your planet tag is handed to the client at construction (`VITE_AMP_PLANET_TAG`); reads/writes/subscribes never touch it. Resolve/search matter only when you discover *other* planets across federations.

**Publishing a name (node operator).** A name enters the directory when a node operator registers it into a federation's NameService channel — a signed governance write, not a consumer call:

```bash
amp name register <fqdn> --target <planet-UID> [--federation <UID>] [--vault transport:addr …]   # alias: amp ns
```

### 4.7 Joining a federation with an invite

An invite is **how you join a federation**, and **federation membership
is the authorization to publish names** (§4.6). You don't need it to read or write
your *own* home planet — that works the moment you log in (§0) — but you **do**
need it to register your planets / names into a federation and be discoverable
across orgs (it mints your member keys on your side). This is the bootstrapping
step for the cross-org / licensee workflow. Log in first (§4.1), then join with the
invite:

```
POST /api/v1/invite/accept            (Bearer)
     Body:     { InviteText: string, Passphrase: string }
     Response: { PlanetID: string, MemberID: string, InviteID: string, JoinState: JoinState, RedeemedAt: string, TxID: string }
     // 202 Pending; 201 newly Confirmed; 200 Confirmed no-op (empty RedeemedAt and TxID).
     // RedeemedAt is a full base32 UID, not Unix seconds; TxID is the journaled
     // join request.  Do not re-accept to poll: every accept submits a new request.
```

Accept's refusals, each the `{ Code, Message, TxID? }` envelope (`TxID` present
when a request was journaled before the failure — wait on it, do not re-accept):

| HTTP | `Code`          | Meaning                                                                                    | Retry?                              |
|------|-----------------|--------------------------------------------------------------------------------------------|-------------------------------------|
| 400  | `BadRequest`    | `InviteText` undecodable (a mangled paste fails the CRC), malformed body                   | no — fix the input                  |
| 403  | `Forbidden`     | the passphrase did not open the token, the invite expired, no permission to join           | no                                  |
| 404  | `NotFound`      | reserved for a planet this node never carries; no accept path answers it today (a policy not yet synced is `503 NotReady`) | no — another node, or a reissue     |
| 409  | `TxRejected`    | the policy is Paused, or this node's verifier refused the journaled request (`TxID`)        | Paused: later; refused: no          |
| 410  | `NotFound`      | the invite is revoked (terminal): ask for a reissue; or this node removed the planet this boot | no — a reissue; the dropped planet returns only after a node restart |
| 429  | `RateLimited`   | this member's accept budget is spent (each accept costs one attempt before the stretch)     | after `Retry-After`                 |
| 501  | `Unimplemented` | the in-memory dev backend (§14.7)                                                          | no                                  |
| 503  | `NotReady`      | the node cannot answer yet: its policy not yet synced, host bring-up, no vault connection   | after `Retry-After`                 |

Two retryable shapes exist on every endpoint, and only these two: `429 RateLimited`
and `503 NotReady`, each with `Retry-After` in seconds.  The SDK's `AmpError`
exposes them as `retryable` and `retryAfter` (and `txID` when the envelope
carries one).  A `503 NotReady` also answers a channel read, an item read, an
edit chain or `/media/resolve` while the node's anonymous session is still
minting, and `/invite/issue` during host bring-up.

- `InviteText` is the invite's **universal URL** `https://{fqdn}/invite#{body}`
  (the sealed token rides the URL fragment, so a click never sends it to the
  host) — or its bare amp-base32 body. Whitespace / newline / case-tolerant, so
  it survives copy-paste and transit; a mangled paste fails the CRC cleanly.
- `Passphrase` is chosen by the issuer and delivered **out-of-band**. The node
  refuses one below the floor: at least 12 characters. Spaces, capitals and
  punctuation (`. , ; : ! ? ' " - _ /`, brackets) are not counted and do not
  matter; letters, digits, emoji and symbols such as `# $ % @ * + =` count, and
  `&` reads as "and". So `Blue Moon, 42 tacos!` and `bluemoon42tacos` open the
  same invite. Anyone who captures the token can guess at the passphrase
  offline, so choose an odd phrase no one would guess.
- Returns `501` `Code: "Unimplemented"` on the in-memory dev backend (§14.7 —
  the invite family needs the host-bridged backend); live on a host-bridged
  operated node.
- A planet's founders and root admins issue invites — `POST /api/v1/invite/issue` (§14.4).

From the SDK:

```ts
const { PlanetID, MemberID } = await client.joinWithInvite({
  inviteText: 'https://{fqdn}/invite#…',   // the universal URL, or its amp-base32 body
  passphrase: '…',                          // out-of-band
});
// JoinState says where you stand: `JoinConfirmed` is a member, `JoinPending` waits
// for a founder's admission act (reads only; writes refuse until then).  Accepting
// again submits a new request.  What you can do with your own planets from here —
// brand them yourself, and who registers their names — is §4.8.
```

**Issuing, revoking, and listing invites** (issue and revoke: founders and root admins; list: any session; Bearer, host-bridged):

```
POST /api/v1/invite/issue      Body { Planet, Passphrase, MaxRedemptions?, Access?, ExpiresAt?, VaultAddrs? }
                               Response { PlanetID, InviteID, InviteText }   // 201
POST /api/v1/invite/revoke     Body { Planet, InviteID? | InviteText?, Rotate? }   // 200
GET  /api/v1/invite/list?planet={UID}    Response { Policies: [{ InviteID, MaxRedemptions, Status, ExpiresAt?, Admitted, Redemptions:[{ Member, RedeemedAtUnix, JoinState }] }] }   // RedeemedAtUnix: unix seconds
```

`MaxRedemptions` selects the invite kind: **0** (or omitted) mints a single-use
pre-minted slot; **> 0** mints a multi-use self-mint policy that many members
join off one URL, each minting their own identity. `Access` (`ReadWrite`, …) is
what each joining member is granted; `ExpiresAt` is unix seconds (0 = the planet's
bootstrap TTL). `revoke` is **terminal** (reissue, never un-revoke); `Rotate`
also rotates the planet epoch to retire the token-held key (only a founder
whose key the node holds). `list` shows each policy's redemption ledger with each
member's standing (`JoinState`: `JoinConfirmed` once the founder's admission act
covers the join, `JoinEnded` once suspended or revoked) and `Admitted`, the count
of founder admission acts, a since-suspended member's included. The ledger holds
covered joins only; a request still waiting appears in `amp invite list`, for a
founder or root Admin.

```ts
const { InviteID, InviteText } = await client.issueInvite({
  planet, passphrase, maxRedemptions: 25, access: 'ReadWrite',
});
const { Policies } = await client.listInvites(planet);
await client.revokeInvite({ planet, inviteId: InviteID, rotate: true });
```

Bootstrapping with no SDK code yet? **The Bearer is your login `SessionToken`**
(§4.1). With the SDK you never handle it — `client.login()` stores it and
`client.joinWithInvite()` sends it; for a raw curl, read `SessionToken` from a login
response into `$AMP_TOKEN`:

```bash
# Wallet (SIWE) needs a signed challenge — easiest via the SDK login, which then
# holds the session for you; the email scheme is a plain POST once provisioned.
AMP_TOKEN=$(curl -sX POST https://{your-node}/api/v1/login \
  -H 'Content-Type: application/json' \
  -d '{"Scheme":"email","Email":"you@org","Password":"…"}' | jq -r .SessionToken)

curl -sX POST https://{your-node}/api/v1/invite/accept \
  -H "Authorization: Bearer $AMP_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"InviteText":"https://{your-node}/invite#…","Passphrase":"…"}'
```

---

### 4.8 Your own planets — mint, brand, register

Joining a federation (§4.7) is not the same as founding a planet in it. One rule
fixes the boundary: **the web bridge refuses governance-law attrs**
(`LawPlanetEpoch`, `LawMemberEpoch`, `LawChannelEpoch`, `LawPlanetOrigin`,
`LawEquivalence`) — a browser cannot address governance at all. Planet genesis
posts exactly that attr, so **no browser call mints a planet**, and none is
planned.

| Act | Web client (Bearer session) | Native `amp` CLI |
|---|---|---|
| Home planet | ✅ auto-minted on your first login (§0) — one per member, private | ✅ same |
| Another planet | ❌ no member wire verb — your node operator mints one for you (`POST /api/v1/admin/planet/create`, admin-gated, public only) | ✅ `amp planet found "<label>"` (private by default, `--public` for anonymous-readable) |
| Brand it, `NamedBy` included | ✅ member-authorized `invoke` — below | ✅ `amp brand set <planet-UID> --namedby <FED-UID>` |
| Register an FQDN into a federation | ❌ no wire verb — your federation's node operator registers it, or take the CLI path | ✅ `amp name register` (`AOM/O4-standard-procedures.md` §4.10) |
| Resolve a name + judge trust | ✅ `POST /api/v1/resolve` (§4.6) | ✅ |

**Branding your planet is a member act — and it is the back-edge.**
`Brand.Identity.NamedBy` is what turns a resolve from `Unchecked` into
`Verified` (§4.6), and the verb that authors it is member-authorized:
`amp://~/home/planet/brand/<planet-UID>`, routed as a verb-RPC (§4.3). The gate
is the planet's own authority — its founder, or an `Access_Admin` on its root —
**not** the node operator's admin allowlist, so a web-only partner brands its
own planet with no node-operator involvement. Address the op at the planet's single
canonical Brand cell: `Attr` = `amp.Brand`, `ItemID` = that attr's own UID
(resolve it once, §5.8); a batch addressed anywhere else is rejected.

```ts
const [brand] = await client.resolveTags(['amp.Brand']);   // ID = the canonical Brand cell
await client.invoke(`amp://~/home/planet/brand/${planetUID}`, [{
  Kind:    'upsert',
  Channel: planetUID,        // the verb re-addresses to the canonical cell
  Attr:    'amp.Brand',
  ItemID:  brand.ID,
  Value: {
    Identity: {
      AppName:   'Your App',
      AppDomain: 'app.example.com',
      NamedBy:   { UID: '<FED-UID>' },   // the federation you joined (§4.7)
    },
    AppHomeURL: 'https://app.example.com',
  },
}]);
```

The Brand you post is the planet's **complete replacement** identity card, not a
patch — send every field you want kept (§10.1). A UID-bearing field rides an
`amp.Tag`, whose JSON form is `{ "UID": "<base32>" }`. A planet with no Brand
resolves `Unchecked`; one whose Brand names a federation that doesn't carry its
record resolves `Refuted` — so brand and register together.

**Private vs public.** There is no per-item visibility flag (§6.4). Privacy is a
genesis-time fact of the planet (`PlanetCharter.Privacy`), not a runtime toggle,
so it can never be flipped later from any surface. A web client's planets are:
its own private home planet, plus whatever planets its node operator minted and
admitted it to. An additional planet of *either* privacy — including a private
org planet — is a genesis act, and genesis is the CLI path below.

**Taking the CLI path** costs a Go toolchain, a box to run `ampd` on, and
epoch-key custody; it buys self-serve genesis and name registration (§14.8). The
procedures ship in this bundle: `AOM/O4-standard-procedures.md` §4.18 is the
end-to-end mint-and-connect walk, §4.17 stands up your own replica node, §4.10
publishes a name, §4.6 joins a planet by invite from the CLI side.

---

## 5. `@art-media-platform/web/react` — React API Reference

Thin wrappers over §4, on the `./react` subpath (`import { AmpProvider, useAmpAuth, … } from '@art-media-platform/web/react'`). Hooks share a single `AmpWebClient` via `<AmpProvider>`; the root entry stays React-free.

### 5.1 `useAmpAuth()`

```tsx
const { member, login, logout, isAuthenticated, loading, restoring,
        recoverEmail, resetPassword, claimAccount } = useAmpAuth();

await login({ Scheme: 'email', Email: email, Password: password });
await login({ Scheme: 'wallet', Address: address, Signature: signature, Nonce: nonce });
await login({ Scheme: 'did', DID: did, Signature: signature, Nonce: nonce });

await recoverEmail(email);                                    // uniform 202; the code arrives by email
await resetPassword({ token, newPassword });                  // consumes the code, signs in
await claimAccount({ email, token, newPassword });            // activation link → first password, signs in
```

`resetPassword` and `claimAccount` mint a session exactly like `login` — the
member lands authenticated with no second call.  All three throw `AmpError`
code `Unsupported` when the host runs without an email credential store; gate
the email form on that and fall back to wallet login (§4.1).

**Session persistence — a reload lands authenticated.** `login()` persists the
session (Bearer + member, IndexedDB in the browser); on mount `<AmpProvider>`
calls `client.restoreSession()`, which re-validates the stored token against
`GET /api/v1/session` and restores the authed client — member, device
EncryptKey, WebSocket. No SPA-side code needed. The moving parts:

- `restoring` is true until that first restore settles; `loading` folds it in,
  so gating the login screen on `loading` (or `restoring`) avoids a signed-out
  flash on reload.
- A host-rejected token (401) clears the stored session; a transport failure
  keeps it for the next load — a flaky network never signs the member out.
- `logout()` and a 401 on **any** authed call drop the session everywhere:
  in-memory secrets, the persisted record, and `onAuthChange(null)` fires so
  the app lands signed out.
- Storage is per vault URL. Override with
  `new AmpWebClient({ …, sessionStore })` — e.g. `new MemorySessionStore()`
  opts out of durable sessions (SSR/Node fall back to it automatically).

> Imperative calls below — `getWalletChallenge`, `getDIDChallenge`, `resolveTag` — live on the adapter. Get it in any component with `const client = useAmpClient();`.

**Wallet sign-in (SIWE + multi-wallet).** The `'wallet'` scheme is **EIP-4361 (Sign-In with Ethereum)** over any EVM wallet — primer + a drop-in `useWalletLogin()` hook: [`docs/siwe-primer.md`](docs/siwe-primer.md). Discover the user's wallet(s) with **EIP-6963** so the picker shows each by name + icon — the brand lives in the UI, never on the wire (MetaMask, Coinbase, Rainbow, … all flow through the same `personal_sign`):

```tsx
const client    = useAmpClient();   // adapter for the challenge fetch below
const providers = new Map();
window.addEventListener('eip6963:announceProvider', (e) => providers.set(e.detail.info.rdns, e.detail));
window.dispatchEvent(new Event('eip6963:requestProvider'));   // each wallet announces { info: { name, icon, rdns }, provider }

// user picks `provider` from the list (render info.name + info.icon), then:
const [address] = await provider.request({ method: 'eth_requestAccounts' });
const challenge = await client.getWalletChallenge(address);   // server builds the domain-bound SIWE message
const signature = await provider.request({ method: 'personal_sign', params: [challenge.Message, address] });
await login({ Scheme: 'wallet', Address: address, Signature: signature, Nonce: challenge.Nonce });
```

The host renders the EIP-4361 message bound to its own domain (anti-phishing); `getWalletChallenge` takes the address so the canonical SIWE serialization stays server-side.

**DID sign-in (`did:key` Ed25519 / `did:pkh:eip155`).** Same challenge → sign → submit shape, requesting the challenge by DID instead of address:

```tsx
const challenge = await client.getDIDChallenge(did);   // GET …/login/challenge?did=<uri>
const signature = await signChallenge(did, challenge.Message);  // ed25519 for did:key; personal_sign for did:pkh:eip155
await login({ Scheme: 'did', DID: did, Signature: signature, Nonce: challenge.Nonce });
```

For `did:pkh:eip155` the signer is the same EVM-wallet `personal_sign` as above (the DID just carries the address), and the resulting member is identical to the `wallet` path. For `did:key` the signer is whatever holds the Ed25519 private key (client-custody is an open UX question).

### 5.2 `useAmpQuery<T>()`

```tsx
const { data, loading, hasMore, loadMore, refetch } =
  useAmpQuery<ProjectSnapshot>('projects', 'snapshot', {
    limit: 50,
  });
```

The hook subscribes via WebSocket automatically and re-renders on updates — **once a session exists**: the WS connects on login, so an anonymous client's reads are one-shot fetches with no live updates (refetch to observe changes). `data[i]` carries `ItemMeta` fields underscore-prefixed. Options are `itemID` (single-item read), `limit`/`after` (the server-enforced ItemID pagination window), and `planetTag` (per-call planet, overriding the constructor default). Two scoping rules the hook enforces: a per-call `planetTag` that differs from the client default makes the rows **fetch-only** (the WS binds the session planet — §4.5 — so live events would be another planet's), and an `itemID` read merges events for that item only. On WS reconnect the hook refetches automatically (§4.5).

#### Address, don't filter

amp is **address-is-query**: the `(channel, attr)` address *is* the scope, and the only ordering is the server-enforced ItemID window (`after`/`limit`, tag.UID byte order — §4.2). There is deliberately no server-side `orderBy` or `filter` predicate — a query option that *looks* scoped but isn't would ship pages rendering every member's rows while the developer believes they're filtered.

- **Scope by address, at write time.** Data that will be read per-member (or per-room, per-project) is written to a per-scope attr — `widgets/instance.{memberID}`, `projects/meta.{ownerID}` — so the read and the subscribe are naturally scoped by the substrate, not by a client predicate (§4.5, §11).
- **Order by the ItemID window.** Page with `after`/`limit`; the server enforces the window. Need an application ordering (recency, rank)? Derive the ItemID deterministically so byte order *is* your order, or sort the fetched page in view code.
- **View transforms are presentation — name them that way.** Sorting or searching *fetched rows* client-side is fine, but keep it visibly presentational (`sortView(...)`, `searchView(...)` over `data`), never spelled like a server query — a reader must be able to tell "the substrate scoped this" from "this page rearranged what it happened to fetch."

### 5.3 `useAmpMutation()`

```tsx
const { tx, invoke, create, upsert, remove, withdraw, loading } = useAmpMutation();

// One TxMsg, many ops — atomic, single signature:
const results = await tx([
  { Kind: 'upsert', Channel: 'projects', Attr: 'labels',   ItemID: l1, Value: lv1 },
  { Kind: 'upsert', Channel: 'projects', Attr: 'labels',   ItemID: l2, Value: lv2 },
  { Kind: 'upsert', Channel: 'projects', Attr: 'articles', ItemID: a1, Value: av1 },
  { Kind: 'remove', Channel: 'projects', Attr: 'circles',  ItemID: c1 },
]);

// Verb-RPC — route the batch to an app handler instead of a cabinet commit (§4.3).
// The write path for a channel you hold only Access_ReadOnly on; the app authors the write:
const posted = await invoke('amp://~/forums/post', [
  { Kind: 'create', Channel: 'threads', Attr: 'posts', Value: { body, threadID } },
]);

// Single-op convenience wrappers (each is one one-op tx under the hood):
const itemID = await create('projects', 'snapshot', value);   // the new item's ID, or '' if the write produced no result
await upsert('users', 'profile', member.ID, patch);
await remove('projects', 'snapshot', itemID);
await withdraw('shares', 'link', itemID, {
  reason: 'Departed',
  rationale: 'left the team',
  // subject + delegation are optional — omit when the signer is the subject.
  // (WithdrawOpts keys are camelCase — an SDK option bag, never serialized.)
  subject: deceasedMember.ID,                            // delegated path — a delegate withdraws on the subject's behalf
  delegation: delegationAddress,                         // base32-packed amp.Address
});
```

`tx(ops)` is the canonical write — all ops in one batch ride a single TxMsg under a single encryption context, with one signature, sealed by your host on a private planet (`SECURITY-amp-web-kit.md`). A debounced project save with 50 entity changes is **one** TxMsg, not 50. Mixing encryption domains in one batch (planet-public alongside private-channel ops) is rejected — split into separate `tx()` calls.

`invoke(verbURL, ops)` posts the same op batch to an app verb handler (`amp://~/{app}/{verb}`) instead of committing to a cabinet — the write path for channels you hold only `Access_ReadOnly` on, where the app authors the durable write (§4.3).

**Edit verbs carry their base.** On an op that edits an existing item (e.g. `amp://~/forums/moderate`), set `BaseEdit` to the `_EditID` your UI DISPLAYED (`AmpItemMeta._EditID` from the read that rendered it). The SDK emits it into the op value as `BaseEdit_0`/`BaseEdit_1` — exact uint64 halves — which the app consumes as the edit's base, so a concurrent edit is resolved against what you saw rather than against whatever the app last loaded (omitting it authors wildcard: the app's own loaded edit). On the embedded-host divert (below) the host's own key signs and its Commander bases on its loaded edit; `BaseEdit` rides the HTTP path only.

**Embedded-host divert.** When the SPA runs inside the Unity host and the host advertises a native handler for the verb (`window.__amp.bridgeVerbs`), `invoke` diverts the op to the host so the member's OWN key signs the write. The host bridge carries **exactly one op per diverted invoke** — a multi-op `invoke` on a diverted verb throws a typed `AmpError` (`BadRequest`); issue one `invoke()` per op there. In a plain browser (no `window.__amp`) multi-op invokes ride the HTTP path unchanged, and the app authors the write.

`upsert` accepts any client-supplied `tag.UID` for the item. For singleton items, derive a stable UID from a well-known name — generate it at build time with `forge` or resolve it once via `client.resolveTag('settings:theme-preference')` (§5.8) — or reuse the member's own UID directly. The `scheme:identifier` form matches CAIP-10 / DID conventions.

### 5.4 `useAmpUpload()`

```tsx
const { upload, progress, uploading } = useAmpUpload();

const blobRef = await upload(file, 'projects', { attr: 'media' });
// blobRef.Cell is the BlobRef cell the node wrote (§4.4) — keep it with the
// BlobRef: the follow-up item write is your application's record; captions,
// tags, attribution all go in the item value (UploadOpts.metadata is a
// reserved form field the server drops):
await upsert('projects', 'media', blobRef.UID, {
  blobRef,
  filename: file.name,
  caption,
  tags: ['vacation'],
});
```

`progress` ticks once per chunk ack on the chunked path (server-acknowledged
percent, §4.4) and steps 0 → 100 on a single-POST upload — `fetch` exposes
no byte-level upload events. Gate spinners on `uploading`.

### 5.5 `useAmpMedia()`

```tsx
const { url, loading, contentType, byteSize, error, refresh, generation } = useAmpMedia(blobRef, planetTag?, cell?);
// url is the server's /www/{UID}.{ext}?t=<media token>; pass to <img>, <video>, <audio>, or download <a>
<video key={generation} src={url ?? undefined} onError={() => void refresh()} controls />
```

The URL is **the credential**: a member resolve answers `/www/{UID}.{ext}?t=<media token>`, a token bound to that blob, your session and its generation, valid for the token lifetime (default one hour; the same URL is answered for re-resolves inside that window, so the browser cache holds) — `/www/` carries no Bearer and no cookie, and a gated asset answers 404 to any GET without a valid token. Treat the URL as a short-lived secret: never log it, never persist it (persist the `BlobRef`), never put it where a `Referer` can carry it to a third party. A URL also stops serving when the node unpublishes an idle asset (no request for 5 minutes) or a node operator signs the member out everywhere. A player that buffered, paused, and seeks later sees that 404 on the media element — bind `refresh` to `onError`: one resolve round answers a URL that serves (fresh token past the lifetime), `generation` increments, and keying the element on it reloads the source (or call `load()` yourself). `refresh` is idempotent — an error that was not an expiry re-resolves harmlessly and the element reports it again.

Pass the cabinet's `BlobRef` whole: the server publishes and serves under the
POSTED Tag's `ContentTypeRaw` (empty ⇒ `text/plain`), so a bare UID string —
accepted — publishes under `/www/{UID}.plain` and serves as an
`application/octet-stream` download; its `Cell` (the upload's BlobRef cell)
rides along, so a sealed blob resolves by it without a `cell` argument — at
once on the node that answered the upload (it answers once the cell is in your
cabinet); another node refuses it (404) until it has synced the planet's
journal, and `refresh()` re-resolves.
Resolves via `POST /api/v1/media/resolve`
(`client.resolveMedia(blob, planetTag?, cell?)`); there is no client-built URL —
when resolve fails `url` is null and `error` carries the failure (a revoked
session fails here, as 401).

### 5.6 Sealed-box helpers (§6.2)

```tsx
const { seal, open } = useAmpCrypto();

const sealedBytes = await seal(plaintext);            // anonymous-sender to self
const plaintext   = await open(sealedBytes);
```

### 5.7 Cross-planet Address

```tsx
// An amp.Address rides the wire as a single opaque base32 string packing 3–5
// UIDs (element / +edit / +planet).
// The SDK treats it as opaque: pass through the string the server produced.
const addr = addressFromServer;   // a base32 string — use it as-is

// Reading a planet you can reach (a public share, or a cross-planet record) is a
// planet-scoped query today — pass planetTag to query.  The one-call
// resolve(address) REST primitive lands at M5:
const { data } = await client.query(channel, attr, { itemID, planetTag: planetID });
```

### 5.8 Deterministic UIDs — names → `tag.UID`

`(channel, attr, itemID)` are `tag.UID`s derived from string names by amp's `tag.Name` canonization — a regex split on whitespace + punctuation, a case-insensitive lowercase ASCII fold (A–Z → a–z; non-ASCII bytes verbatim), URL-trigger-char (`:` / `/` / `\`) handling, and an atomic word fold (word order is significant). **Don't reimplement this in JS / Swift / C#** — a subtly-wrong port yields UIDs that 404 on attrs that "should exist," and the failure stays invisible until a write lands in the wrong place. Two first-class ways get the right UID without porting the algorithm:

#### Build-time — `forge` codegen (preferred for well-known names)

Generate canonic `TagName` / `TagUID` constants from your `.sdl` keys with [`forge`](https://github.com/art-media-platform/forge), the same codegen amp uses internally (Go, C#, **TypeScript**, Python, and C targets). Your app then references compile-time constants — no runtime round-trip, no registering known keys at boot, and no risk of a hand-typed name drifting from the server's UID:

```bash
go run github.com/art-media-platform/forge/cmd/forge consts your.keys.sdl \
  --ts_out ./src/generated          # a directory; emits ./src/generated/your.keys.consts.ts
```

The platform's own well-known vocabulary already ships generated this way —
`import { std, safe } from '@art-media-platform/web'` gives every
`amp.std.consts.sdl` tag (`std.Attr.*`, precomputed UIDs + canonic `.text`)
and the crypto-kit identities, byte-matched to the Go/C# consts.

#### Runtime — `resolveTag` / `resolveTags` (server canonization)

For names you only learn at runtime — or to warm a cache from the deploy's published catalog — resolve them server-side. The server applies the canonical `tag.Name` rule and returns the UID: one authoritative answer for every binding.

```tsx
// Bootstrap: resolve every well-known name your app uses once, then cache.
const named = await client.resolveTags([
  'projects.labels',
  'projects.polygons',
  'users.profile',
  `widgets.instance.${memberID}`,
]);
// named: { Expr, Canonic, ID }[] — cache in IndexedDB; reuse across sessions.
```

Anonymous and long-cacheable (`Cache-Control: public, max-age=86400`):

```
GET  /api/v1/tag/resolve?expr=amp.member.profile   → { Expr, Canonic, ID }
POST /api/v1/tag/resolve   Body: { Exprs: [...] }   → { Results: [{ Expr, Canonic, ID }, ...] }
```

**Already holding a UID?** A base32 `tag.UID` — 26 digits, rendered grouped `5-5-6-5-5` with `-` separators (e.g. `member.ID`, or an `itemID` from a read) — is already in wire form — pass it straight through. Decoding strips `-` and whitespace, so the grouped and solid forms resolve to the same UID. `resolveTag` round-trips a UID back to the same UID rather than re-hashing it, so mixing names and UIDs in one `resolveTags` batch is safe.

---

## 6. Data Model Conventions

### 6.1 Channel and Attribute Naming

- `(channel, attr)` is a logical bucket addressing CRDT items via `tag.UID`. Both names are tag.UIDs derived from string identifiers (forge-keycomb generated).
- Well-known names live in `amp.std.consts.sdl` under `amp.law/*`, `amp.ledger/*`, `amp.member/*`, `amp.home/*`, `amp.blob/*`, `channel/*`, `item/*`, `session/*`. App-specific names are added in the app's own `consts.sdl` and regenerated via `make generate`. The TS build of that vocabulary ships in this SDK: `import { std } from '@art-media-platform/web'` (§5.8).
- App-specific names should use a deploy-prefix (e.g. `maplable.projects` rather than bare `projects`) to avoid collision with future shared names.
- Names containing `/` are legal in the native attr space and reachable through the web API by percent-encoding the segment (`shares%2Flink`, §4.2); dot-separated names remain a style option.

**Maplable's channel layout (the worked example throughout this SKILL):**

| Maplable concept | channel | attr | itemID convention | Notes |
|---|---|---|---|---|
| Project full state | `projects` | `snapshot` | server project UID | Per-entity item split recommended; see §6.3 |
| Project listing metadata | `projects` | `meta.{ownerID}` | same as snapshot itemID | `{ name, thumbnail, _UpdatedAt, templatePlanet }` — per-owner partition; the "my projects" list reads one attr (§5.2 Address, don't filter) |
| Project share state | `projects` | `share` | same itemID | `{ isPublic, shareUrl, sharedAt, viewCount }` |
| User profile | `users` | `profile` | member UID | `{ displayName, firstName, lastName, theme, accentColor }` |
| User defaults | `users` | `defaults` | member UID | per-field `{value, ts}` for LWW |
| User BYOK keys | `users` | `api_keys_overrides` | member UID | **sealed bytes only — see §6.2** |
| Widget instances | `widgets` | `instance.{memberID}` | uuid | per-member partition for clean subscribe |
| Project templates | `templates` | `definition` | uuid | admin write; member read |
| Shareable view links | `shares` | `link` | short slug | written on a separate public planet — see §6.4 |

### 6.2 Storing user-supplied secrets (BYOK)

User-supplied API keys (Cesium Ion, OpenRouter, Mapbox, etc.) **must not** land in plaintext channel items. Channel items are readable by every member of the planet who holds the planet epoch key, and a memory scrape of the local epoch key cache exposes them post-hoc. The right pattern:

Channel item values are JSON, so the sealed bytes go on the wire as a base64
string (a raw `Uint8Array` does not survive `JSON.stringify`).  Use the
`bytesToBase64` / `base64ToBytes` helpers on the way in and out.

```tsx
import { bytesToBase64 } from '@art-media-platform/web';
import { useAmpMutation, useAmpCrypto } from '@art-media-platform/web/react';

function ApiKeysForm() {
  const { upsert } = useAmpMutation();
  const { seal } = useAmpCrypto();

  async function saveKey(slot: 'cesium' | 'openrouter' | 'mapbox', plaintext: string) {
    const sealed = bytesToBase64(await seal(new TextEncoder().encode(plaintext)));
    // Read-modify-write: each slot is sealed independently
    const current = await getApiKeysItem();          // returns Record<slot, base64 string>
    const next = { ...current, [slot]: sealed };
    await upsert('users', 'api_keys_overrides', member.ID, next);
  }
}
```

```tsx
import { base64ToBytes } from '@art-media-platform/web';
import { useAmpCrypto } from '@art-media-platform/web/react';

async function useCesiumIonToken() {
  const { open } = useAmpCrypto();
  const { data } = await client.query<{ cesium?: string }>('users', 'api_keys_overrides', { itemID: member.ID });
  const item = data[0];
  if (!item?.cesium) return null;
  const plaintext = new TextDecoder().decode(await open(base64ToBytes(item.cesium)));
  // Use it for one outbound request; don't persist outside this scope.
  return plaintext;
}
```

The `seal/open` primitives wrap `safe.Encrypt.Seal` / `safe.Encrypt.Open` against the session member's `EncryptKey` — a sealed box (anonymous-sender). The sealed bytes are opaque to anyone but the sealing member, including admins, vault relays, other planet members, and even a future memory snapshot of `eks.keys`.

That `EncryptKey` is **device-local and auto-managed**: the client generates it on first login and persists it in browser storage (IndexedDB), then installs it on every later login — so `seal`/`open` work for any logged-in member with no setup. Because the private key never leaves the device, scope is **same-device**: a member who clears storage or signs in on another device re-derives a fresh key there and re-enters their (re-enterable) BYOK secrets. Cross-device "seal on phone, open on laptop" is a deliberate non-goal of this model — see `SECURITY-amp-web-kit.md`. Surface the trade-off in your UI so it isn't a surprise — e.g. label a BYOK field *"Stored on this device only — re-enter it when you sign in elsewhere."*

The default kit is **Poly25519** (X25519 + XChaCha20-Poly1305 + HKDF-SHA256) — pure JS via `@noble/curves` + `@noble/ciphers` + `@noble/hashes` (the SDK's only runtime dependencies), no WASM. It is the **only kit in the default bundle**; P-256 (YubiKey-attached members) and secp256k1 (crypto-wallet members) register when their auth schemes ship and are absent until then. Bundle-minimization is **transparent** — there is no separate entry point or build flag to set: importing `@art-media-platform/web` and sealing BYOK pulls Poly25519 plus the three `@noble/*` packages and nothing more, so a card or widget that only seals secrets stays small.

Envelope layout, byte-compatible with `safe.KeySpec.Encrypt.Seal/Open` Go-side:

```
seal output = eph_pub (32) || nonce (24) || ciphertext+tag   // Poly25519
```

A payload sealed in TS opens cleanly Go-side and vice versa. The local round-trip is locked in `src/crypto/poly25519.test.ts`; byte-level interop is locked bidirectionally in `src/crypto/interop.test.ts` and `stdlib/safe/poly25519/poly25519_interop_test.go`, which open the same Go-sealed and TS-sealed vectors on both sides.

For vanilla-JS consumers without React, the same surface is reachable as client methods:

```ts
const client = new AmpWebClient({ vaultUrl, planetTag });
await client.login({ Scheme: 'email', Email: email, Password: password });
// login() auto-installs the member's device-local EncryptKey, so seal/open
// are ready here.  Call client.setEncryptKey(...) only to override with a key
// sourced elsewhere; null on logout.

const sealed = await client.seal(new TextEncoder().encode(plaintext));
const plain  = await client.open(sealed);
```

The lower-level `seal(plaintext, recipientPubKey)` / `open(sealed, recipientKeyPair)` exports cover the case where the consumer sealed for another member (e.g. an address handoff).

Where the third-party API supports it (OpenRouter scoped tokens, Stripe Connect customer-scoped keys), prefer split-capability shape: the secret stays on the device, the device exchanges it for a derived per-call capability, and only the capability rides the wire.

### 6.3 Item size discipline

`PlanetEpoch.MaxTxMsgSize` defaults to 4 MB. Large monolithic JSON values (a multi-megabyte project snapshot blob) replicate the entire payload on every save and burn quota fast. Two corrections:

- **Split by entity bucket.** Prefer `projects/labels/{itemID}`, `projects/articles/{itemID}`, etc., over a single `projects/snapshot/{itemID}` blob. The CRDT-merge surface narrows to the changed entities; cross-device subscribe fires per change.
- **Move binaries to BlobRef.** Anything larger than ~64 KB belongs on the BlobRef path (§4.3), not inline JSON. The item references `blobRef.UID` and the blob streams via `/www/{UID}.{ext}`.

### 6.4 Public reads & sharing

amp does NOT have a per-item visibility flag. Public-readable content lives on a separate planet operating in public mode (`PlanetCharter.Privacy = PrivacyMode_Public` at genesis — see `SECURITY-amp-web-kit.md`). Genesis-time means exactly that: no surface flips a planet's privacy afterwards, and a web client cannot genesis one (§4.8).

#### Node operator setup (one time per deploy)

The node operator founds the share planet once and registers it with the running `ampd` host:

```bash
# After wallet-login via the web (POST /api/v1/login scheme=wallet),
# pass the resulting Bearer token to the CLI:
AMP_TOKEN=<bearer> amp planet found <name> --rest --public
# → { "PlanetID": "<base32 UID>", "Tag": "<canonic>", "Public": true }
```

The host then records that planet as anonymous-readable so the registration survives restarts. Where that fact is stored is on the node operator's side and substrate-native — see §10; it is not something your app ships or reads.

#### Anonymous read URL shape

Once registered, anonymous reads against the share planet skip the Bearer gate:

```
GET /api/v1/channels/{channel}/attrs/{attr}/items?planetTag=<share-name-or-UID>
GET /api/v1/channels/{channel}/attrs/{attr}/items/{itemID}?planetTag=<share-name-or-UID>
```

Either form (canonic name or base32 UID) resolves to the same planet via `tag.Parse`. Writes (POST/PUT/DELETE/withdraw) against the share planet still require Bearer — anonymous reads, member writes.

#### Sharing flow

1. The user clicks Share on a project. The web app copies (or canonical-forks) the project's `snapshot` from the app's main planet onto the share planet. Author attribution is stripped by default; the author can opt in.
2. The share planet's `shares/link` item carries the slug → public-snapshot pointer.
3. Anonymous viewers read the share planet via the channels-prefixed path above without `Authorization`. Only the share planet allows anonymous reads — the app's main planet still requires auth.
4. To unshare, the user posts a `Withdraw` against the share planet's snapshot item; the public bytes survive in the share planet's journal but the consumer sees both the original and the withdrawal — see §7.

A whitelabel deploy registers two planet tags in its config: the app's main planet and the share planet. Each `AmpWebClient` binds one default `planetTag` that rides its every call; read another reachable planet by passing a per-call `planetTag` to `query` — anonymous against a registered share planet, authenticated otherwise.

### 6.5 Identity & member shape

`AmpIdentity` carries:
- `ID` — the member's `tag.UID` on this planet.
- `DisplayName` — auto-generated callsign or user-set.
- `Email?` — optional, only present when the auth scheme exposes it.
- `PlanetID` — the planet this member is scoped to.
- `Kind?` — `tag.UID` resolving to a `LawMemberKind_*` definition. Default `LawMemberKind_Person`. Apps surface this in UI but do NOT gate behavior on it; communities decide what each Kind can do via per-channel ACC, not via protocol-level rules.
- `Address?` — 0x-prefixed wallet address; present for wallet-scheme members.

A given human can have many `MemberTag`s — one per planet they belong to. Cross-planet equivalence is an Equivalence claim, not an automatic merge.

---

## 7. Soft delete & withdrawal

The chronicle is immutable. `DELETE /api/v1/channels/{channel}/attrs/{attr}/items/{itemID}` writes a tombstone — a TxOp that the resolved-state view interprets as "no longer authoritative." Bytes survive in the journal bound by retention.

For records about a member that the member wants disowned (a project shared on a public planet, a profile attribution), the right primitive is **Withdraw** — a parallel signed signal. `withdraw('shares', 'link', itemID, { reason, rationale })` writes a Withdraw record. The original item stays signed and visible; consumers see both the original and the withdrawal, and choose honoring policy (suppress, redact, recontextualize). Withdraw reasons (the `WithdrawReason` union — the wire value is the bare enum name) are `Consent`, `Inaccuracy`, `Outdated`, `Coerced`, `Forgotten`, `Departed`, `InviteRecall`, `Retracted`. A reason is required — a withdraw with no reason is rejected, so there is no "unspecified" value in the union.

### 7.1 Wire surface

A `withdraw` op carries the full withdrawal information set:

```typescript
// WithdrawOpts is the SDK option bag (camelCase — never serialized directly;
// the client maps it to the wire shape):
interface WithdrawOpts {
  reason:     WithdrawReason;     // one of the WithdrawReason values (bare string)
  rationale?: string;             // free-text; for human / future-being readers
  subject?:   string;             // base32 member UID — defaults to signer if omitted
  delegation?: string;            // base32-packed amp.Address; proves authority when subject != signer
}
```

On reads, the withdrawal comes back as the `_Withdrawn` companion alongside the
original Item — wire shape, PascalCase:

```typescript
interface WithdrawNote {
  Reason:      WithdrawReason;
  Rationale?:  string;
  WithdrawnAt?: string;           // ISO-8601 — server-observed timestamp
  WithdrawnBy?: string;           // signer's member UID, base32
  Subject?:    string;            // who the withdrawal speaks for, base32
  Delegation?: string;            // base32-packed amp.Address proving authority
}
```

`Subject == WithdrawnBy` is the common case — the signer is the subject. They differ only when an authorized delegate (Memorial speaking for a deceased member, GDPR delegation, etc.) issues the withdrawal on the subject's behalf; then `delegation` cites the record that grants that authority.

### 7.2 UX distinctions

| Verb | Maps to | Used for |
|---|---|---|
| Delete | `remove` | "Remove this from my project list" — the author removes their own record |
| Unshare | `withdraw` | "Take down the public copy" — record stays signed; consumers see the withdrawal |
| Forget me | `withdraw` with `Reason=Forgotten` | "Right-to-be-forgotten" request; per-jurisdiction node operators may also delete bytes locally to comply with law |
| Memorial unshare | `withdraw` with `subject` + `delegation` | An authorized delegate withdraws on behalf of someone who can no longer act for themselves |

A query for an item returns the latest version AND any withdraw signals citing it. Consumers MUST surface both.

---

## 8. Cards & WebRect-hosted forms

A **card** is a small, self-contained HTML document that renders inside a Unity `WebRect` Pane (3D/XR) or as a 2D drawer in a desktop browser. The same HTML works in both. Cards are how amp builds forms, item-detail views, AI-generated UI, and partner widgets.

### 8.1 Cards are detail views, not list-renderers (the activate-to-open rule)

A card is the detail view of a **single item**, opened on activation. Lists are rendered natively by the host — Cesium glyphs on a map, native rows in a Unity scroll view, DOM elements in a browser SPA — drawn from the underlying CRDT items. Tapping an item opens its card in a Pane.

Concretely, a Maplable map with 300 labels does NOT render 300 WebRect cards; it draws 300 native Cesium pins from `projects/labels/{itemID}` items, and tapping one opens its detail card in a single Pane. WebView count typically stays ≤5 active at a time. The same rule applies to Unity inventory grids, contact lists, file browsers, and any other dense surface — render the list natively, open the card on activate.

This keeps the card pattern viable on phones, XR headsets, and embedded surfaces where 100+ WebViews would be a non-starter.

### 8.2 Why cards are web HTML, not native

- AI agents generate cards in seconds; native UI takes weeks.
- Forms, inputs, file pickers, and Stripe checkout work natively in HTML.
- A card deployed once renders identically on phone, tablet, desktop, and XR.
- Maplable widget cards, Tunr playlist cards, and third-party partner cards all sit inside the same Pane mechanism with the same affordances.

> **Tunr** is a separate amp app — a music / playlist surface — that happens to render its UI as cards. It is **not** the WebRTC **TURN** relay protocol; the names collide but are unrelated. Your app's own WebRTC/TURN usage is independent of anything in this SDK.

### 8.3 Card lifecycle

```
1. Host (Unity or browser) opens a Pane on item activation:
   {vaultUrl}/cards/{card-type}?token=<sessionToken>&planet=<planetTag>&...
2. app.www serves the HTML.  The card's <head> declares its title, intents,
   sized hints, and focus model via <meta name="amp:card:*"> tags.
3. On load, a script the Pane injects posts the <meta name="amp:card:*"> tags to
   the host as one amp.card.manifest message over the host transport (the node's
   CSP blocks a value-returning script); the Pane configures the WebView from it,
   on a trusted origin only. /amp/bridge.js, the card's first script, installs
   window.amp and attaches to the Pane's transport hook.
4. The card calls amp.read / amp.write / amp.subscribe / amp.upload to bind
   to amp state.  Live updates from cross-device edits land via amp.subscribe.
5. The card handles forms via amp.submit; back-nav via amp.back.  The Pane
   responds to amp.navigate / amp.setTitle / amp.setVar.
6. On Pane close, the card receives a beforeunload event; the WebView
   cleans up.
```

### 8.4 Card manifest (HTML head)

```html
<meta name="amp:card:title"        content="Add Label">
<meta name="amp:card:intents"      content="form,navigation">
<meta name="amp:card:size:hint"    content="320x640">
<meta name="amp:card:focus:model"  content="trap">       <!-- trap | passthrough -->
<meta name="amp:card:back:handles" content="true">       <!-- card consumes back -->
```

The manifest reaches the Pane as one `amp.card.manifest` message posted by an injected page-load script (AD-app-www §6.5); each load starts as a plain browser page. Manifests survive AI generation because they're standard meta tags.

### 8.5 `window.amp` Bridge IDL

```typescript
interface AmpBridge {
  // ── Identity ──
  member: { ID: string; DisplayName: string; PlanetID: string; Kind?: string } | null;
  item: { PlanetID: string; ChannelID: string; ItemID: string };  // the card's subject, from the card URL's ?planet= &channel= &item= ('' when absent)
  theme: Record<string, string>;                // the host's CSS custom properties, set on :root at attach; {} until then
  onReady(cb: (amp: AmpBridge) => void): void;  // the host attached; member is set

  // ── Data ──
  read(channel: string, attr: string, itemID: string): Promise<any>;
  list(channel: string, attr: string, opts?: ListOpts): Promise<any[]>;
  tx(ops: TxOp[]): Promise<TxReceipt>;         // batched write — one TxMsg, N ops
  // TxReceipt = { txID: string; accepted: boolean } — "transmission received; queued for delivery + processing"
  write(channel: string, attr: string, itemID: string, value: any): Promise<void>;  // sugar: tx with one upsert
  remove(channel: string, attr: string, itemID: string): Promise<void>;             // sugar: tx with one remove
  withdraw(channel: string, attr: string, itemID: string, opts: WithdrawOpts): Promise<void>;
  subscribe(channel: string, attr: string, cb: (event: SubscriptionEvent) => void): () => void;

  // ── Media ──
  upload(channel: string, opts?: UploadOpts): Promise<BlobRef>;
  resolveMedia(blob: BlobRef, planetTag?: string, cell?: Address): Promise<BlobRef>;  // returns blob with URI (stream URL) set; cell = the BlobRef cell a sealed blob resolves by (§4.4)

  // ── Sealed secrets ──
  seal(plaintext: Uint8Array): Promise<Uint8Array>;
  open(sealed: Uint8Array): Promise<Uint8Array>;

  // ── Card navigation ──
  close(): void;                              // the host closes the card (its Pane or drawer)
  navigate(cardUrl: string): void;            // push next card on the stack
  back(): void;                               // pop current card
  setTitle(title: string): void;              // card tells Pane its title
  focus(elementID: string): void;             // request keyboard focus
  onBack(cb: () => boolean): void;            // intercept back; return true to consume
  onFocusChanged(cb: (hasFocus: boolean) => void): void;
  onScroll(cb: (delta: number) => void): void;  // iPod-wheel input

  // ── Form submission ──
  submit(form: FormPayload): Promise<SubmitResult>;
  // FormPayload = { intent: string; values: Record<string,any>;
  //                 channel?, attr?, itemID? }
  // SubmitResult = { ok: boolean; itemID?: string; error?: string }

  // ── Live vars (Card ↔ Pane) ──
  setVar(key: string, value: any): void;
  onVar(key: string, cb: (value: any) => void): void;
}
```

`ListOpts` is `{ limit?, after?, filter? }` — `limit`/`after` are the §4.2
pagination window; `filter` is a **host-side presentational convenience** (an
equality hint the host may apply to the rows it fetched), never a server
predicate — scope by address per §5.2, don't lean on it.

`AmpBridge` and its helper types (`ListOpts`, `TxReceipt`, `FormPayload`, `SubmitResult`) ship in the SDK — `import type { AmpBridge } from '@art-media-platform/web'` for card-author autocomplete, and importing the package augments `window.amp` on the global `Window`.

A card's first script is `/amp/bridge.js`, served by `app.www`: it installs `window.amp`, attaches to the host's transport hook (`window.__amp`) when one is present, and logs every call to the console when none is — the same file runs in a Unity Pane and in a plain browser, so a card carries no fallback shim. The host installs its hook after the page's own scripts ran, so `amp.member` is `null` until then; `amp.onReady(cb)` is the card's cue (it fires at once when already attached). No client injects the IDL.

#### Server route — `/cards/{cell}[/asset]`

`app.www` serves card bundles at `/cards/{cell}` (anonymous; no Bearer required). Each cell is a flat directory containing `index.html` and any sibling assets. The canonical cells ship embedded in the `ampd` binary; a node operator's drop at `{homePath}/cards/{cell}/` shadows the embedded copy for whitelabel customization without a rebuild.

Cell names match `[A-Za-z0-9_-]+` and the filesystem is the registry (no allowlist). `/cards/{cell}` redirects (301) to `/cards/{cell}/`, which serves `index.html` so sibling assets resolve under the cell. Path traversal returns 404. Non-GET/HEAD verbs return 405. `/amp/bridge.js` is served beside the cards route (`application/javascript`, `Cache-Control: no-store`) and is `'self'` under the card CSP.

Every response carries a strict CSP that locks the cell to its own origin:

```
default-src 'none';
script-src 'self';
style-src 'self' 'unsafe-inline';
img-src 'self' data: blob:;
font-src 'self' data:;
connect-src 'self';
frame-ancestors 'self';
base-uri 'none';
form-action 'self'
```

Inline `<script>` is forbidden — JS ships as a sibling file (`card.js`). Inline `<style>` blocks are permitted for skinning convenience. `postMessage` is the bridge to the parent frame and is not gated by CSP.

The canonical example cell (`cards/example/`, shipped embedded in `ampd`) exercises every Bridge IDL verb and is the recommended starting template.

### 8.6 Card template

A card is a small sibling-file bundle: `index.html` references `card.css` and `card.js` as siblings. No bundler step; the bundle is the deploy unit.

```
cards/settings/
  index.html
  card.css
  card.js
```

```html
<!-- index.html -->
<!DOCTYPE html>
<html>
<head>
  <meta name="viewport" content="width=device-width, initial-scale=1, user-scalable=no">
  <meta name="amp:card:title"        content="Settings">
  <meta name="amp:card:intents"      content="form">
  <meta name="amp:card:size:hint"    content="320x640">
  <meta name="amp:card:focus:model"  content="trap">
  <link rel="stylesheet" href="card.css">
</head>
<body>
  <div class="row"><span>Display Name</span><input id="name" class="input"></div>
  <div class="row"><span>Theme</span>
    <select id="theme" class="input">
      <option value="dark">Dark</option><option value="light">Light</option>
    </select>
  </div>
  <button id="save" class="btn" type="button">Save</button>
  <script src="/amp/bridge.js"></script>
  <script src="card.js"></script>
</body>
</html>
```

```javascript
// card.js — strict-CSP-safe: no inline handlers, no eval.
const amp = window.amp;

async function load() {
  const profile = await amp.read('users', 'profile', amp.member.ID);
  if (profile) {
    document.getElementById('name').value  = profile.displayName || '';
    document.getElementById('theme').value = profile.theme || 'dark';
  }
}
async function save() {
  const result = await amp.submit({
    intent:  'updateProfile',
    channel: 'users', attr: 'profile', itemID: amp.member.ID,
    values: {
      displayName: document.getElementById('name').value,
      theme:       document.getElementById('theme').value,
    },
  });
  if (result.ok) amp.back();
}
document.getElementById('save').addEventListener('click', save);
amp.onReady(load);   // amp.member is set once the host attaches
```

Inline `<style>` blocks are permitted (the served CSP allows `'unsafe-inline'` for styles); a sibling `card.css` is preferred for anything more than a handful of rules.

### 8.7 Card guidelines

1. **One card per item.** A card is the detail view of one item, not a list-renderer. Lists render natively in the host. (See §8.1.)
2. **Sibling-file bundle.** `index.html` + `card.js` + `card.css` in one directory. No bundler. AI agents emit the whole directory at once.
3. **External scripts, the bridge first.** `<script src="/amp/bridge.js">` then `<script src="card.js">` — the served CSP forbids inline `<script>`. Inline event handlers (`onclick="…"`) are forbidden for the same reason; bind via `addEventListener`.
4. **Viewport 320x640.** Phone portrait, half-screen. Scales inside any Pane size.
5. **Touch-first.** 44px minimum tap targets. No hover-dependent UI.
6. **CSS variables for theme.** All colors via `--amp-*`; the Pane injects the planet theme.
7. **Always use `window.amp`** for data; never `fetch` directly.
8. **Manifest in `<head>`** so the Pane can introspect title and intents.
9. **`amp.submit(...)`** for forms; `amp.write(...)` for direct CRDT writes; both work, `submit` carries an `intent` the Pane can act on.
10. **Standalone debug.** Without a host, the served bridge logs every call to the console for browser-only testing.

---

## 9. Cross-planet addresses

Amp is many planets, not one. A user's home planet, a project's collaboration planet, a public-share planet, a partner organization's planet — each has its own `tag.UID`. An item is addressed across planets by an `amp.Address` — on the wire a single opaque base32 string packing 3–5 UIDs (element / +edit / +planet). (`Address` is the cross-planet addressing token throughout the SDK and wire; it carries the element/planet identity.)

```tsx
// An Address arrives from the server (e.g. on a read or a share); the SDK
// treats it as opaque — use the string as-is.
const addr = addressFromServer;

// Embed `addr` in a share link or a withdraw delegation.  Reading the cited record
// today is a planet-scoped query against its planet (anonymous if that planet is a
// registered public share); the one-call resolve(address) REST primitive lands at
// M5.
```

Cross-planet addressing is the substrate for shareable links: the share URL embeds the packed Address string, and the public viewer's `@art-media-platform/web` resolves it via the public planet without auth. Cross-planet equivalence claims sit on top: a member who exists on multiple planets can publish an Equivalence asserting that two `MemberTag`s refer to the same self.

---

## 10. Whitelabel & Deploy Configuration

Two things get conflated; keep them apart:

- **Your app's own branding is yours.** Your web UI — logo, theme, copy, fonts — lives in your app. amp never dictates your chrome.
- **Per-deploy *host* configuration belongs to the node operator and is invisible to your SDK code.** The identity of the planets you display, the web origins allowed to call the host (CORS), the anonymous-readable share planet, deep-link schemes, and the admin allowlist are configured by whoever operates the `ampd` deploy and enforced by the host. **Your client is constructed with exactly `vaultUrl` + `planetTag` (+ an optional share-planet tag) and nothing else** — typically build-time env vars (`VITE_AMP_VAULT_URL`, `VITE_AMP_PLANET_TAG`, `VITE_AMP_PUBLIC_SHARE_PLANET_TAG`). You never ship, fetch, or parse a deploy-config file.

A single `ampd` can host many planets/orgs at once; that multi-tenancy is a host capability, not something your app coordinates.

### 10.1 Deployment vs. Signed Substrate Channels

The durable model: per-deploy configuration is **signed, chronicle-tracked facts on the substrate**, rotated by a signed write — never a static file hand-edited-and-restarted. There is no consumer-facing config file to build against. Three records, by purpose:

**1. A planet's identity — its `Brand` record.** Each public / org planet carries one `Brand` item at a fixed CRDT address (the `amp.Brand` attr on the planet's head node), admin-signed and edit-chained — so a rebrand (rename, domain change, scheme update, federation roam) is a single signed edit, no restart and no re-genesis. Fields: `AppName`, `AppDomain`, `OrgName`, `OrgHomeURL` / `AppHomeURL`, `URLSchemes`, `Targets[]` (per-platform installs, each an `AppTarget` — incl. `AppleTeamID`), `Links[]`, `CrateSnapshotURL`, `BundledCrates`, `TemplateSet`, and `NamedBy` (the federation that names this planet — the §4.6 back-edge). The personal home planet is "naked" (no `Brand`); its display name is `PlanetEpoch.Label` ("Home").

> **Display-only — the durable security rule.** A planet's substrate `Brand` is read for **display only**: planet header, picker tile, publisher attribution. Because it is admin-mutable, it is **never** read for app *behavior*. Every behavioral field — your deep-link schemes, link host, install targets, crate feed — is read from your **build's own factory brand** (bundled in the app / SKU), never from a planet's `Brand`. So a planet rebrand changes what it *displays as*, never what your app *does*. (One resolver returns `planetBrand ?? factoryBrand` for display; behavioral code reads the factory directly.)

**Reading it from the SDK.** `client.getBrand(planetTag?)` reads the planet's `Brand` off its head-node anchor over the standard items rail and returns `PlanetBrand { brand, namedBy, trustState, resolution? }` — or `null` for a planet with no Brand authored (a naked home planet; render `PlanetEpoch.Label` instead). `namedBy` is the base32 federation UID from `Brand.Identity.NamedBy` (the §4.6 back-edge; `''` when unset). `trustState` is the host resolver's verdict on the Brand's **claimed** `Identity.AppDomain` (obtained via the anonymous `resolve()`; `'Unchecked'` when no domain is claimed or no federation names it), with the full `ResolveResponse` riding as `resolution`. The verdict binds `(FQDN → resolution.PlanetID)`, not the planet you queried — when `resolution.PlanetID` differs from your planet's UID, the domain claim points elsewhere: surface it, never render a Verified badge. React: `useAmpBrand(planetTag?)` → `{ brand, loading, error }`. The wire types (`Brand`, `BrandIdentity`, `AppTarget`, `AppLink`, `CrateRef`, `AmpTag`) are package exports; consumption stays read-only — authoring a Brand is a node-operator act with no browser binding (§12).

**2. Host gating config — CORS origins + admin allowlist.** The web origins authorized to call the host (the CORS allow-list) and the node operator's admin allowlist (who may hit `/api/v1/admin/*`) are **node-operator HTTP-gating config, not planet governance**. Stable field semantics: a list of allowed origins (`https://maplable.com`, `*.maplable.com` — never pair `"*"` with credentials; see `SECURITY-amp-web-kit.md`) and a list of admin member-IDs (`eth:0x…`, `email:…`; empty fails closed → every admin call `403`). Stored on the node operator's side, per whitelabel domain — never in your bundle or code path.

**3. The share planet.** Anonymous-readable content lives on a separate public planet (`PlanetCharter.Privacy = PrivacyMode_Public`); the node operator founds it once and registers it host-side (§6.4). Your client points at it via `VITE_AMP_PUBLIC_SHARE_PLANET_TAG`.

**What this means for you:** none of this is in your bundle or code path — construct with `vaultUrl` + `planetTag` (+ share tag). What your node operator needs *from you*, once, at deploy time is a short, stable list: the web origins to allow (CORS) and the share-planet name. The field *semantics* are the stable integration surface; where they're stored is on the node operator's side and changes nothing in your integration.

> **Node operators:** the host reads CORS, the admin allowlist, and the share-planet UID from node-operator config (`app.brand.json` per whitelabel domain; documented in `deploy/`). It is deliberately **not** part of the consumer contract — don't build against the file. Planet identity and deep-link display are substrate-native `Brand`, resolved from the federation NameService — not this file.

---

## 11. Common patterns

### List with pagination

```tsx
// Per-owner scope lives in the ADDRESS (attr partition), not a filter
// predicate; pages ride the server-enforced ItemID window (§5.2).
const { data, hasMore, loadMore, loading } = useAmpQuery<ProjectMeta>('projects', `meta.${member.ID}`, {
  limit: 20,
});

return (
  <>
    {data.map(p => <ProjectCard key={p._ItemID} project={p} />)}
    {hasMore && <button onClick={loadMore} disabled={loading}>Load More</button>}
  </>
);
```

### Optimistic update

```tsx
const { upsert } = useAmpMutation();
async function rename(itemID, newName) {
  await upsert('projects', 'meta', itemID, { name: newName });
  // useAmpQuery re-renders with the new value as soon as the WS update arrives.
}
```

### File upload with preview

```tsx
const { upload, progress } = useAmpUpload();
const [preview, setPreview] = useState(null);

async function handleFile(file) {
  setPreview(URL.createObjectURL(file));   // instant local preview
  const blobRef = await upload(file, 'projects', { attr: 'media' });
  await upsert('projects', 'media', blobRef.UID, { blobRef, filename: file.name });
  // upload's blobRef.URI is host-instance- and session-scoped (§4.4: it carries
  // your media token) — fine for an immediate preview; the item persists the
  // BlobRef itself, never its URI.
}

// Later reads re-resolve from the persisted BlobRef, passed WHOLE (§5.5): its
// ContentTypeRaw decides the served MIME type + extension.  Never pass
// `item.blobRef.UID` — a bare UID resolves as text/plain (`/www/{UID}.plain`) and serves as a download.
function MediaItem({ item }) {
  const { url } = useAmpMedia(item.blobRef);          // or client.resolveMedia(item.blobRef)
  return url ? <img src={url} alt={item.filename} /> : null;
}
```

### Anonymous public-share read

```tsx
// Constructed without a session — the share planet is open-read.  The
// constructor planetTag rides every query this client makes, so these reads
// hit the SHARE planet (not a session planet — there is no session here).
const shareClient = new AmpWebClient({ vaultUrl, planetTag: import.meta.env.VITE_AMP_PUBLIC_SHARE_PLANET_TAG });
const { data } = await shareClient.query<{ snapshotChannel: string; snapshotAttr: string; snapshotItemID: string }>('shares', 'link', { itemID: slug });
const link = data[0];
// Follow the pointer with a planet-scoped read on the same public planet:
const { data: snap } = await shareClient.query(link.snapshotChannel, link.snapshotAttr, { itemID: link.snapshotItemID });
```

### Cross-device subscribe for widget instance

```tsx
const { data } = useAmpQuery('widgets', `instance.${member.ID}`, {});
// fires on every cross-device edit by this member; per-member partition makes the
// subscribe naturally scoped without a filter predicate.
```

---

## 12. What NOT to do

1. **Prefer `@art-media-platform/web`** over raw `/api/v1/*` fetches for every endpoint it wraps — login, tx, channels, upload, media, tag-resolve, invites, subscriptions. The client wraps the wire shape with typed errors, durable session rehydration, and sealed-box helpers; raw fetches will accumulate bugs. A handful of node-operator/consumer endpoints have no client method yet (`/resolve`, `/search`, `/federation/peers` §4.6; `/governance/grant` §14.4; `…/items/{itemID}/edits` §4.2) — those you call directly against the wire contract until a wrapper lands.
2. **Never store user-supplied secrets unsealed** in channel items. Run `seal()` before `upsert`. Plaintext API keys in `users/api_keys_overrides` is the single most common security mistake.
3. **Never assume immediate consistency.** Writes propagate over WebSocket; design UI optimistically.
4. **Never push SecurityEvent telemetry** to a replicated channel. Audit logs and rate-limit notifications are local-only.
5. **Never use `window.fetch`** inside a card. Always go through `window.amp.*`.
6. **Never gate UX on `member.kind`** at the protocol layer, and **never encode a payment/subscription tier in it**. `Kind` is an identity taxonomy (Person / Group / Agent / Memorial), not an entitlement. Apps may surface Kind in UI; model billing tier as app data + per-channel ACC (§14.4).
7. **Never name specific crypto algorithms** in code or docs. Use `seal/open`, `sign/verify`, `hash`, `safe.KeyRef`.
8. **Never build on bulk namespace enumeration.** `/api/v1/search` is Bearer-gated, best-effort discovery over the federations your session is a member of — not a public directory dump, and never anonymous. Resolve exact FQDNs you already know; don't crawl. (§4.6)
9. **Never call a node-operator verb (`/api/v1/admin/*`) from browser JS.** The node-operator Bearer is higher-privilege than a member session; putting it in XSS-exposed script is how an org gets its planet defaced and members mass-minted. These verbs deliberately have no browser client method — drive them from server-side tooling (a Stripe webhook, an ops script, the `amp` CLI), where the admin Bearer lives (§14.4). The one SDK surface is `AmpAdminClient` on the **Node-only** subpath `@art-media-platform/web/admin` (currently `issueEmailCredential`): it is excluded from the root export, refuses to construct in a browser, and the `operator-go-only` drift manifest pins which verbs may bind there — never import it from browser code.

---

## 13. Glossary

AOM citations refer to the design docs shipped in the bundle's `AOM/`
directory (reading guide: [`docs/aom-index.md`](docs/aom-index.md)).

| Term | Meaning |
|---|---|
| **Planet** | A self-governing community with its own members, channels, and encryption keys (`AOM/DD-architecture-overview.md`). |
| **Channel** | Precisely: a `(node, attr)` cell plus its behavior contract — channel ≈ NodeID + AttrID (`AOM/DD-architecture-overview.md` §0). The SDK's `channel` parameter names the node, itself a `tag.UID` — commonly resolved from a name, but ANY UID serves: the forums example writes posts under `Channel: topicID`. |
| **Nodes-as-channels** | The idiom above — an item's own UID serving as the node its child data lives under (a topic's posts, a member's widget instances): nesting without schema (`docs/concepts-primer.md`). |
| **Attribute (attr)** | A typed data field within a channel; addressed by `tag.UID` (`AOM/SD-content-substrate.md`). |
| **Item** | A single CRDT record, identified by `tag.UID`. |
| **Edit** | A versioned update to an item; CRDT-merged (`AOM/SD-edit-resolution.md`). |
| **Genesis** | The founding ceremony of a planet — the first TxMsg, welding the identity facts later edits cannot forge (founder signatures, epoch-key root); an optional founding `Brand` edit rides it, admin-mutable after like every Brand field (`AOM/DD-name-service.md` §2.2). |
| **Cabinet** | The substrate store a planet's channel items commit into — the destination of a normal `tx`. A verb-RPC (`invoke`) bypasses it; the app then authors the cabinet writes itself. |
| **Host writer session** | A host-owned session an app uses to author writes on members' behalf — e.g. the forums host service founds the board planet and lands every post (`AOM/AD-app-forums.md` §3.4). How `Access_ReadOnly` members still get content written. |
| **TxMsg** | A signed transaction containing one or more data ops; its payload is encrypted when it is sealed under an epoch key, as member content is on a private planet. |
| **Verb-RPC** | A `POST /api/v1/tx` carrying `InvokeURL: amp://~/{app}/{verb}` — routes the batch to an app's verb handler (host-internal `TxCommitFlags_Invoke`, not journaled) which authors the durable write itself; the write path for `Access_ReadOnly` channels. SDK `invoke()` (§4.3). |
| **Epoch** | A key rotation period; new epoch = new encryption key for the planet. |
| **ACC** | **Access Control** — the per-channel grant engine deciding which TxOps may enter a planet: who may read, write, or govern each channel. Grants are committed as a `ChannelEpoch` via `POST /api/v1/governance/grant` (§14.4). |
| **BYOK** | **Bring Your Own Key** — sealing user-supplied secrets client-side (`seal`/`open`, §6.2) under a device-local EncryptKey, so hosts, admins, and other members never see plaintext (`SECURITY-amp-web-kit.md`). |
| **BlobRef** | A reference to a binary blob stored outside the TxMsg. |
| **Vault** | The storage-and-sync half of an `ampd` node. A relay vault (holding no member's keys) cannot read sealed content; your host's vault holds your keys and can. |
| **Portal** | `app.www` — the unified HTTP service inside `ampd` (`/www/*` asset streaming, REST, WebSocket, deep links, static sites, cards) (`AOM/AD-app-www.md`). |
| **Member** | An authenticated identity within a planet. Its `Kind` is a `tag.UID` resolving to a `LawMemberKind_*` (Person / Group / Agent / Memorial) — an identity taxonomy, never an entitlement (§6.5, §12; `AOM/SD-substrate-agnostic-members.md`). |
| **MemberProof** | An HMAC of a derived proof key over TxID, carried on every sealed tx; a relay vault requires it but cannot check it, and no node checks it today. |
| **WebRect** | A Unity 3D Pane that renders a web card. |
| **Pane** | The surface hosting one card: a Unity WebRect or a 2D browser drawer. Cards target their Pane via `window.amp` (§8). |
| **Panel** | A Unity-host UI region that arranges and manages Panes. Card authors never address a Panel directly — the Pane is the card's whole world. |
| **Card** | A self-contained HTML document rendered as the detail view of a single item, opened on activation. Speaks to amp via `window.amp`. |
| **Card manifest** | `<meta name="amp:card:*">` tags in a card's `<head>` declaring title, intents, focus model. |
| **Address** | The cross-planet addressing token — on the wire a single base32 string packing 3–5 UIDs (element / +edit / +planet). The SDK treats it as opaque (use the base32 string as-is). Carries the element/planet identity. |
| **Equivalence** | A symmetric claim that two addresses refer to the same thing in a stated context. |
| **Withdraw** | A signed signal that the signer no longer consents to a cited record. Carries `subject` (whose consent) + optional `delegation` (a packed Address citing the record that grants authority) when a delegate speaks for someone else (`AOM/SD-withdrawal-consent.md`). |
| **Share planet** | A planet operating in `PlanetCharter.Privacy = PrivacyMode_Public` mode — anonymous-readable, member-writable. The node operator founds it (`amp planet found <name> --rest --public` / `POST /api/v1/admin/planet/create`) and registers it host-side; see §6.4 / §10. |
| **Admin endpoint** | The node-operator tier: `POST /api/v1/admin/*` (planet create, planet brand, forums reserve, email-credential issue) — Bearer + per-org admin allowlist, called from server-side tooling / CLI only. Deliberately has **no browser client method** (§12); email-credential issue binds in the Node-only `AmpAdminClient` (`@art-media-platform/web/admin`); the wire shapes live in `amp.SDK/amp/webapi` and are drift-guarded via the `operator-go-only` manifest. |
| **ChannelEpoch** | A channel's per-epoch ACC + access grants. Committed via `POST /api/v1/governance/grant` (§14.4). |
| **NameService** | amp's federation directory — resolves a registered FQDN to the planet that serves it and where its vault is dialable. `resolve` is anonymous; `search` / `federation/peers` are Bearer-gated. See §4.6; `AOM/DD-name-service.md`. |
| **FQDN** | A fully-qualified domain name (`spaces.example.com`) registered in a federation's NameService and resolvable to a planet. |
| **Federation** | A planet whose NameService channel names other planets; the unit of namespace reachability. Anonymous `resolve` answers over the federations your host carries, `search` over those your session is a member of. |
| **TrustState** | A resolve verdict — `Verified` / `Refuted` / `Unchecked` — from checking the planet's `Brand` back-edge against the answering federation. The UI must not silently pick when it isn't `Verified`. |

### 13.1 Planet-Relationship Words

The words for a person's or a node's relationship to a planet follow the
platform lexicon (AOM `GR-planet-relationships.md`, an internal shelf this
bundle does not ship); this section carries its user words. UI labels,
confirms and help use them verbatim. A brand may change tone and the display
noun "planet" (e.g. "station"), never an act word, its meaning or a
consequence line. A *reserved* word names an act that is not built: no
surface offers it. GR §2–§4 and this section are two copies kept by hand, with
no check that they agree.

| Act | Meaning |
|---|---|
| **Found a planet** | Start a planet and sign its charter; its founders, privacy and declaration are fixed for its life. |
| **Invite** · **Revoke invite** · **Pause / Resume invite** | A founder or admin issues a passphrase-sealed invite, usable until used up, expired, paused or revoked; revoking an invite removes no one who already joined. |
| **Join** (UI: "Join with Invite…") | Use an invite and its passphrase to become a member of the planet (§4.7). |
| **Follow** · **Unfollow** | Sync a planet without membership; the follower cannot post, and members are not told. On a private planet, sealed content stays unreadable to a follower — member content included, unless a node from before sealing by default wrote it (`SECURITY-amp-web-kit.md`). Unfollow stops syncing and removes this device's copy. An app default once unfollowed is not followed again automatically. |
| **Remove a planet from a node** (node operator) | A founder or node-operator session stops a node syncing a planet and reclaims its storage; peers keep their copies and no membership changes. |
| **Rotate keys** | Founders replace the planet's key; only active members receive it; content sealed under earlier keys stays readable to whoever holds them. |
| **Add member** | Founders or admins enroll a member by public key, without an invite; such a member cannot receive a private planet's keys. |
| **Withdraw consent** | Publish a signed request that records about you no longer represent you; readers decide, and nothing is deleted (§7). |
| **Sign out everywhere** | End every web session of your identity on this node (§4.1). |
| **Sign a member out everywhere** (node operator) | An admin-allowlisted session ends every web session of one member on this node. |
| *Reserved* | **Remove from this device** · **Resign membership** · **Revoke membership** · **Suspend member / Reinstate member** |

| Role or state | Meaning |
|---|---|
| **Identity** | The keys this app made for you, or the wallet or email you sign in with, plus your home planet. A device-made identity lost without a backup is lost with every membership it holds. |
| **Member of {planet}** | Holds an active membership record on that planet; always scoped to a planet. |
| **Following** (badge) / follower (prose) | Syncs a planet without membership; not on its roster. |
| **Founder** | Signed the charter at founding; fixed for the planet's life. |
| **Admin** · **Moderator** | Admin: full control of channels and member access. Moderator: approves, hides and withdraws posts; no member or key management. |
| **Home planet** | Your own planet: your planet list, follows and settings; you are its founder; it cannot be resigned, unfollowed or removed. |
| **Public planet** · **Private planet** | Public: anyone reads, members post. Private: members post; member content is sealed under the planet's key and readable only by key holders, unless a node from before sealing by default wrote it (`SECURITY-amp-web-kit.md`). Fixed at founding. |
| **Node operator** | Runs a node that stores and serves planets; a node holding a member's keys (every web member's) can read that member's planets. |
| **Watchdog** | A member whose grant carries a capability record or a scope whitelist; it writes the data plane only inside those scopes. |

Status words: **Active · Suspended · Revoked**; **Resigned** is reserved.
UI copy never says: "join" for follow · "drop", "leave" or "delete" for a planet ·
"kick" or "ban" · "create planet" or "genesis" · "redeem" or "accept invite" ·
"revoke" for sign-out · "owner" · "custodian" · "confidential" or "encrypted
planet" · a bare "operator" or "host" for the node operator.

---

## Wire-Contract Drift Guard

The JSON wire SHAPES in this SDK are hand-mirrored between Go
(`amp/webapi/webapi.types.go`) and TypeScript (`src/types.ts`) — the JSON-wire
idiom needs hand-shaped TS.  The tag/const VOCABULARY is not: `src/generated/`
compiles from the same `.consts.sdl` sources as the Go and C# consts
(`make generate`), so vocabulary identity holds by construction and the drift
suite asserts it byte-for-byte (canary UIDs + exact crypto-kit UIDs).  Shared
golden fixtures pin the shape contract so drift on either side fails tests
instead of shipping:

- **Fixtures** — `amp/webapi/testdata/*.json` (shipped in the bundle at
  `webapi/testdata/`, so `npm test` runs the TS guard from either view):
  login (all credential schemes),
  tx/item (`_ItemID`/`_EditID`/`_FromID` metadata keys), subscribe frames,
  edit chains, the full invite family (issue/accept/revoke/list with ledger
  rank), vault endpoints (base64 `Address` — opaque bytes, not a UID),
  media/Tag shapes (`ContentTypeRaw`), the node-operator tier (planet
  create/brand, forums reserve, email issue — `operator.json`), enum-name
  goldens (AccessLevel / WithdrawReason / InviteStatus / TrustState), and the
  CryptoKitID small-int ↔ `tag.UID` mapping.  `operator-go-only.json` is the
  enforcing manifest for the node-operator tier: the Go side requires its shapes
  registered in the drift guard; the TS side requires that NO client binding
  exists for them (§12).
- **Go side** — `go test ./amp/webapi/` decodes every fixture with
  `DisallowUnknownFields` and asserts a lossless re-marshal.
- **TS side** — `npx vitest run src/drift.test.ts` checks every fixture
  against hand-listed per-interface key tables (the tables ARE the drift
  guard) plus the enum and kit-mapping goldens.

When a shape changes intentionally, update the fixture and both tables in the
same change — the fixture is the contract; Go is the reference implementation.

## 14. Deploying amp: topologies, identity & versioning

This section answers the architecture questions that come up when an existing product — with its own auth, its own payments, its own offline story — folds amp in. It describes the **current** model; where something isn't built yet, it says so and gives the bridge.

### 14.1 Deployment topologies — where the vault runs

**The web SDK is a pure client — it never builds, embeds, or runs a vault.** For a web app the vault is an `ampd` host that a node operator already runs, reached over HTTPS (§0). The shapes below describe where *that host* lives — a node-operator / deploy concern, not something your web build ships.

An `ampd` host is a full peer: it stores, signs, encrypts, and relays.

- **Shared cloud vault (the default for a web app).** One `ampd` on a server is the rendezvous point for cross-device sync and multi-member collab; your client connects to it over HTTPS (`https://{your-node}`). Simplest to operate; the app needs the server reachable to read / write.
- **Embedded local vault (ADVANCED — bundled desktop/Electron only; *not* a web build).** Bundle `ampd` (or the `libampd` shared library) inside a desktop / Electron app and spawn it as a child process / link it in-process. The user *is* the vault; reads, writes, and seals work with no network — this is what preserves an **offline-first** desktop product. It is the one topology that ships the Go host (cross-compile per target — darwin-arm64/x64, win-x64/arm64, linux-x64 — and code-sign each), and it is **not** part of an AMP Web Kit integration. Reach for it only if you are explicitly building a bundled native app.
- **Hybrid.** An embedded local vault for offline work plus a cloud vault as a sync / relay peer. CRDT writes queue locally and replicate when the cloud peer is reachable. The native amp model for a desktop app, not a bolt-on.
- **Self-hosted & federated (the licensee path).** A partner runs their *own* `ampd` and is therefore their own node operator — their own CORS, planets, and admin, with no per-deploy config handoff to you. They join the wider network by **federating** with a parent deploy, so their planets are discoverable through it (and vice-versa). See §14.8.

A pure-JS / WASM in-process vault is **not** on the near-term path; the embeddable unit today is the native host (`ampd` / `libampd`). For a paid **desktop** app, **hybrid (embedded + optional cloud sync)** is the recommended shape — but a **web** app needs none of this: it connects to an operated node.

### 14.2 Offline membership & feature gating

Be precise about "offline," because it splits in two:

- **Data is offline-first by construction.** Against a local / embedded vault, reads, writes, and `seal`/`open` all work with no network; writes queue and replicate later.
- **The session token is online-issued.** `login()` returns an opaque random `SessionToken` (a Bearer) minted by the host. It is **not** a self-verifiable signed capability, so a *cloud-only* deployment cannot confirm membership while the network is down.

The way to get the equivalent of a locally-verifiable signed license token is the **embedded local vault** (§14.1): the member's signed membership lives in the local host and verifies locally — no phone-home. The *portable* signed capability is the `memberToken` login scheme (`signed(memberID‖ts)`, verified against the member's seated signing key — §4.1) — **available on a host-bridged node**: a co-located client (e.g. a Unity WebView on loopback) has the local `ampd` mint it from the held key, so an embedded deployment issues a verifiable session without phone-home. It returns `501` only on the in-memory dev backend (§14.7).

For a cloud-only build, **degrade gracefully**: when the host is unreachable and entitlement can't be confirmed, disable the gated action cleanly (grey out "Share") rather than letting it fail mid-flight.

### 14.3 Device-scoped / anonymous identity

Two facts that are easy to conflate:

- **Sealing does not require a human identity.** The device-local `EncryptKey` (§6.2) is generated and persisted independently — `seal`/`open` are a property of *the device*, not of an email / wallet / DID.
- **Persisting to a planet requires a session.** Writing a channel item — even a sealed BYOK blob — is a signed TxMsg against a planet, which needs a logged-in member.

There is **no first-class "issue an anonymous device member" API** today — don't wait on one. To ship BYOK before unifying human identity: keep gating app launch however you do now, log the member into their auto-provisioned home planet with whatever credential you already have, and store sealed secrets under a device-stable item ID. Sealing protects the secret from the host and other members regardless; the login is just what gives you a planet to write to.

### 14.4 Membership tiers, Stripe, and the admin surface

- **Don't put the tier in `member.kind`.** `Kind` is an identity taxonomy, not an entitlement, and the protocol never gates on it (§12). Model **payment tier as application data** your app reads (e.g. a `members/billing/{memberID}` item) and enforce capability with **per-channel ACC** — gate `projects.share`, `users.api_keys_overrides`, etc. on the member's access grants.
- **The node-operator tier** (`POST /api/v1/admin/*`, Bearer + the node operator's admin allowlist — node-operator gating config, §10) is four verbs: `planet/create`, `planet/brand`, `forums/reserve`, and `credentials/email/issue` (mints an email-scheme member, returns `{ MemberID, Email }` — what a Stripe webhook calls server-side to provision a paying customer). None has a browser client method, deliberately (§12); `credentials/email/issue` binds in the Node-only `AmpAdminClient` (`@art-media-platform/web/admin`), and the wire shapes live in `webapi/webapi.types.go` under the `operator-go-only` drift manifest. Sealed invites are the *member-session* surface instead: `POST /api/v1/invite/issue` mints a single- or multi-use sealed invite (with `/revoke` + `/list`) and `POST /api/v1/invite/accept` joins its planet (accept is the client-side join — §4.7; both Bearer, both need the production `SessionBackend` and return `501` on the in-memory dev backend).
- **The tier → ACC grant surface is wired:** `POST /api/v1/governance/grant` (Bearer) commits a channel's complete `ChannelEpoch` — `MemberGrants` + `DefaultGrants`, plus an optional `Parent` channel and cited attestations. Semantics are **latest-wins-REPLACE**: to change one member's grant, read the current epoch, modify it, and re-commit the whole set (read-modify-write). This is where you enforce the tier you modeled as app data (above) — gate `projects.share`, `users.api_keys_overrides`, etc. on these grants, never on `Kind`.

### 14.5 SDK versioning & stability

The SDK is **beta (pre-v400)**. Between minor revs, breaking changes are possible, and there is no public npm channel during beta — you receive a versioned bundle (`amp-web-kit-vNNN[.P].zip`). One source of truth ties it together: the bundle label, the `package.json` version, and the `amp.SDK` git tag are the same revision. **Pin the bundle you integrated** (vendor it / commit the version) rather than floating; upgrade deliberately and re-run your contract tests. At v400 ("Production Ready") it flips to public GitHub Releases under an open license with a semver compatibility promise.

### 14.6 amp as a signaling / coordination plane

amp pub/sub can replace a bespoke signaling server for collab coordination. Pattern:

- Partition by session into a per-room attr — e.g. `webrtc.signaling.{spaceId}`.
- Each peer `upsert`s its offer / answer / ICE candidate as an item; the other peer subscribes and consumes.
- Membership of the room = who can read / write that attr.

Item order is `_ItemID` (tag.UID) byte order, not wall-clock — fine for SDP exchange; design ICE-candidate handling to tolerate reordering. Keep this to the **coordination / checkpoint plane** (§5.4): the media stream itself stays on WebRTC + TURN. No canonical reference implementation ships yet — this is the recommended shape, not a drop-in.

### 14.7 Integration fixtures

For end-to-end tests without a production vault, point the client at a local `ampd` running its in-memory dev backend — it round-trips the exact wire shape (not encrypted, not synced: a contract fixture, not a vault). It answers `GET /api/v1/uploads/node` and refuses a channel under `uploads/` (400) as a node does, but it runs no access control: a write, or an upload, aimed at another member's uploads node succeeds there and answers 403 on a node, so test that refusal against a real `ampd`. The bundle also ships `scripts/e2e-check.mjs`, the login → tx → query → subscribe → withdraw → upload → seal/open end-to-end check the SDK validates against (`VAULT_URL=<portal> node scripts/e2e-check.mjs`; it needs a portal with the wallet-login dev backend). Drive your Stripe **test-mode** webhook at a local fixture vault to exercise provision / expire paths without touching real customers.

### 14.8 Running your own vault & federating (the licensee path)

> **Joining a federation with an invite does not require running your own vault — that's a web-client call (§4.7).** This section is the heavier, self-hosting path: running your **own** `ampd` so your planets are independently hosted and discoverable. A web app on an operated node needs none of it.

When a partner runs their **own** `ampd` (the §14.1 cloud or embedded topology) they are their own node operator — their own CORS, planets, and admin — so there is **no per-deploy config handoff**. What federating with a parent buys them is *discoverability*: their planets resolve through the parent's federation, and the parent's through theirs. A parent federation is itself founded from the CLI — `amp federation found "<label>" --invite-pass … --invite-max … --fqdn <fqdn>` seals the genesis with the founder's own key and emits the multi-use onboarding invite in one act. Two ways to federate with one, both proven over the public member-signed APIs (no special grant — **federation membership is the authorization to publish names**):

- **Join the parent's federation (invited member).** The parent issues an invite (`amp invite issue`) and the partner's node redeems it (`ampd -invite.redeem`), or the parent adds a key the partner holds off-node (`amp tome pubkey`, then the parent's `amp member add`); a closed node refuses `amp invite accept` from a client-held key. The partner becomes a member once the founder admits the request, then registers their own records into the parent's federation: `amp --planet <parent-fed> name register <fqdn> --target <planet> --federation <parent-fed> --vault tcp:their-host:port` (the global `--planet` binds the session to the federation — required from a fresh CLI session). Their names resolve to their planets, carrying their own vault as the bootstrap address.
- **Peer two federations.** The partner runs their *own* federation; the parent links it in with `amp federation peer <partner-fed-UID> --vault tcp:their-host:port`. A resolver then forwards across the directory hop (`ResolveVia`) into the partner's federation. Either side can peer the other.

**Following a federation at boot.** A self-hosted node pins the federations it follows with `ampd -federation <UID>@tcp:host:port` — it dials the bootstrap peer and watches that federation's NameService channel at startup, so its names are carried without a manual resolve-and-pin each boot (connectivity otherwise rides `-vault.peers`).

**Identity & trust.** A partner's planets set `Brand.NamedBy` to the naming federation — the back-edge (§4.6) that lets a resolver return `TrustState: 'Verified'`. Resolved records carry the partner's own `VaultAddrs`, so a consumer reaches the partner's vault **directly** — cross-host, never proxied through the parent.

The CORS boundary from §10 still holds: on a *shared* host the node operator allow-lists web origins; a self-hosted partner sets their own.

**The step-by-step procedures ship in this bundle** — `AOM/O4-standard-procedures.md`: §4.18 the end-to-end mint-and-connect walk, §4.17 your own replica node, §4.10 name publication + the resolve verdicts, §4.6 joining a planet by invite, §4.4/§4.5 the invite artifact and its out-of-band passphrase. They name roles (`<host>`, `<FED-UID>`, `<planet-UID>`, …), never live values; bind them to your own deployment. Sections that run AMP's own nodes are held back and read `(operator)`. Which of these a web client can do without the CLI is §4.8.

---

*This SKILL is maintained by the art.media.platform engineering team. For the protocol primer and primitives, see [`amp.SDK`](https://github.com/art-media-platform/amp.SDK); for the security model, see the companion `SECURITY-amp-web-kit.md` in this bundle.*
