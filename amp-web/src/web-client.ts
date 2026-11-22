/**
 * AmpWebClient — talks the `ampd` `app.www` wire contract.
 *
 * REST:      {vaultUrl}/api/v1/...           (amp.SDK/amp/webapi)
 * WebSocket: {vaultUrl}/ws                   (flat SubscribeFrame fan-out)
 * Media:     {vaultUrl}/www/{UID}.{ext}?t=…    (the URI /media/resolve answers, opaque)
 * Auth:      Authorization: Bearer {sessionToken}
 *
 * Wire JSON keys are PascalCase and UIDs are base32 strings — the SDK passes
 * UID strings straight through (no fixed64 codec).  Native fetch + WebSocket,
 * no external dependencies.
 */

import type { AmpAdapter } from './adapter.js';
import { createAmpCrypto } from './crypto/index.js';
import { AmpError, AmpErrorCode, ampErrorFromResponse } from './errors.js';
import { parseUID } from './uid.js';
import { EmbedBridge } from './embed-bridge.js';
import {
  type EncryptKeyStorage,
  defaultEncryptKeyStorage,
  resolveDeviceEncryptKey,
} from './crypto/keystore.js';
import type { AmpCrypto, KeyPair, PubKeyRef } from './crypto/types.js';
import {
  type SessionStore,
  type StoredSession,
  defaultSessionStore,
} from './session-store.js';
import type {
  Address,
  AmpItemMeta,
  AmpIdentity,
  AmpQueryOpts,
  AmpSession,
  BlobRef,
  Brand,
  ClaimAccountOpts,
  FederationPeerEntry,
  InviteIssueOpts,
  InviteIssueResult,
  JoinWithInviteOpts,
  JoinWithInviteResult,
  InviteRevokeOpts,
  InviteListResult,
  LoginCredentials,
  PlanetBrand,
  ResetPasswordOpts,
  ResolveResponse,
  SearchMatch,
  SignOutEverywhereResult,
  SubscriptionEvent,
  TagResolution,
  TrustState,
  TxOp,
  TxResult,
  UploadOpts,
  UploadsNodeResponse,
  WalletChallenge,
  WithdrawNote,
  WithdrawOpts,
  WithdrawReason,
} from './types.js';

// The planet-level Brand anchor (SKILL §10): one item per planet at
// (amp.HeadNodeID, std.Attr.Brand, std.Attr.Brand.UID).  The channel is the
// head node's base32 UID (canonic constant, not a hashed name); the item ID is
// the amp.Brand attr's own UID — both pinned as goldens in
// web-client.brand.test.ts against the generated consts.
const HEAD_NODE_CHANNEL = '00000-00000-000000-00000-0001r';
const BRAND_ATTR = 'amp.Brand';
const BRAND_ITEM_ID = '5r124-qj5wj-ft5vbp-7wg1p-f48ef';

export interface AmpWebClientOpts {
  vaultUrl: string;       // operated node URL — e.g. https://{your-node}

  /**
   * The planet this client reads/writes by default — it rides every REST call
   * (query/tx/invoke, the single-op item verbs, upload, media resolve) unless
   * the call names its own planetTag.  Client-side default only: the server
   * remains sole authority on what the tag resolves to and whether the session
   * may touch it (resolvePlanet + epoch/ACC gates).  Empty = the session's
   * bound planet.  WebSocket subscribe always binds the session planet — the
   * ws subscribe vocabulary carries no planet field.
   */
  planetTag: string;

  /**
   * Where the member's device-local EncryptKey is held for BYOK seal/open.
   * Defaults to IndexedDB in the browser and an in-memory store elsewhere.
   * Inject a custom store (e.g. an OS keychain bridge) to override.
   */
  encryptKeyStorage?: EncryptKeyStorage;

  /**
   * Where the session (Bearer + member) persists so a reload rehydrates via
   * restoreSession().  Defaults to IndexedDB in the browser and an in-memory
   * store elsewhere.  Inject a custom store to override, or MemorySessionStore
   * to opt out of durable sessions entirely.
   */
  sessionStore?: SessionStore;
}

/** The wire LoginResponse shape every Bearer-issuing endpoint returns (webapi.LoginResponse). */
interface WireLoginResponse {
  SessionToken: string;
  ExpiresAt: number;
  Member: AmpIdentity;
}

/** The wire Item shape returned by list/read endpoints (webapi.Item). */
interface WireItem {
  _ItemID: string;
  _EditID: string;
  _FromID: string;
  _UpdatedAt: string;
  Value: Record<string, unknown>;
  _Withdrawn?: WireWithdrawNote;
  _Address?: Address;
}

/**
 * Chunk size (bytes) for the chunked upload path: a file larger than one chunk
 * rides POST /api/v1/upload/chunk in sequential chunks of this size
 * (UploadOpts.chunkSize overrides; UploadOpts.chunked forces either path).
 * The server's per-request cap is not mirrored here: it ADVERTISES it on
 * every upload-door response (UploadMaxBytesHeader) and the client clamps to
 * it — a chunk past the cap is refused 413 and re-chunked under the cap.
 */
export const DefaultUploadChunkBytes = 32 * 1024 * 1024;

/** The response header on /upload and /upload/chunk carrying the server's per-request body cap (bytes). */
export const UploadMaxBytesHeader = 'X-Amp-Upload-Max-Bytes';

/**
 * Bytes the multipart envelope + form fields may occupy inside the server's
 * per-request cap: a chunk is sized to cap − headroom so the whole body fits.
 */
export const UploadChunkHeadroomBytes = 64 * 1024;

/**
 * JSON for the wire with exact 64-bit integers: a bigint value is emitted as
 * a bare integer literal (uint64 halves such as BaseEdit_0/_1 exceed 2^53, so
 * a JS number would lose digits; the Go side decodes them as fixed64).
 */
export function encodeWireJSON(body: unknown): string {
  // A per-call nonce keeps a user string from ever matching the marker;
  // JSON.stringify escapes the NUL to the six-character "\\u0000", which the
  // un-quoting pattern matches.
  const nonce = Math.random().toString(36).slice(2);
  const text = JSON.stringify(body, (_key, value) =>
    typeof value === 'bigint' ? `\u0000u64:${nonce}:${value.toString()}` : value,
  );
  return text.replace(new RegExp(`"\\\\u0000u64:${nonce}:(\\d+)"`, 'g'), '$1');
}

/**
 * The op batch as the wire carries it: withdraw notes to their wire shape,
 * and the edit-verb rail — TxOp.BaseEdit (a base32 EditID) folded into the
 * value as BaseEdit_0/_1, the two uint64 halves the receiving app consumes
 * (forums.Post fields 7/8; SD-edit-resolution §6.6).
 */
function toWireOps(ops: TxOp[]): Record<string, unknown>[] {
  return ops.map(op => {
    const { BaseEdit, ...wire } = op;
    const out: Record<string, unknown> = { ...wire };
    if (op.Withdraw) out.Withdraw = withdrawNoteToWire(op.Withdraw);
    if (BaseEdit) {
      const [hi, lo] = parseUID(BaseEdit);
      out.Value = { ...(op.Value ?? {}), BaseEdit_0: hi, BaseEdit_1: lo };
    }
    return out;
  });
}

/** A non-final chunk's ack (app.www chunkAck): received = cumulative appended bytes. */
interface WireChunkAck {
  uploadID: string;
  index: number;
  received: number;
}

/**
 * A fresh client-chosen uploadID (≤128 bytes; the server namespaces it per
 * session).  randomUUID is secure-context only, so a plain-http origin falls
 * back to a time+random handle — uniqueness within one session is all the
 * contract needs.
 */
function newUploadID(): string {
  const rng = globalThis.crypto;
  if (rng && typeof rng.randomUUID === 'function') {
    return rng.randomUUID();
  }
  return `${Date.now().toString(36)}-${Math.random().toString(36).slice(2)}`;
}

/** Tag.ContentType() as the server resolves it: lower-cased; empty ⇒ text/plain. */
export class AmpWebClient implements AmpAdapter {
  private vaultUrl: string;
  private planetTag: string;
  private sessionToken: string | null = null;
  private member: AmpIdentity | null = null;
  private ws: WebSocket | null = null;
  private wsSubscriptions = new Map<string, Set<(event: SubscriptionEvent) => void>>();
  private authListeners: Set<(member: AmpIdentity | null) => void> = new Set();
  private wsReconnectTimer: ReturnType<typeof setTimeout> | null = null;
  private wsWasOpen = false;
  private crypto: AmpCrypto = createAmpCrypto();
  private keyStorage: EncryptKeyStorage;
  private sessionStore: SessionStore;
  private restorePromise: Promise<AmpIdentity | null> | null = null;
  private embed: EmbedBridge | null = null;
  /** uploadsNode answers by "planetTag|member", for the session they were given under: an answer with a name left out depends on it. */
  private uploadsNodes = new Map<string, UploadsNodeResponse>();
  private uploadsNodesToken: string | null = null;

  constructor(opts: AmpWebClientOpts) {
    this.vaultUrl = opts.vaultUrl.replace(/\/$/, '');
    this.planetTag = opts.planetTag;
    this.keyStorage = opts.encryptKeyStorage ?? defaultEncryptKeyStorage();
    this.sessionStore = opts.sessionStore ?? defaultSessionStore();
    // Pick up the host-injected embed context: in the Unity host, window.__amp advertises the
    // verbs it handles natively and carries the SSO memberToken (AD-app-forums.md §6.4).
    this.embed = (typeof window !== 'undefined' && window.__amp?.embed) ? new EmbedBridge(window.__amp) : null;
  }

  // ── Internal helpers ─────────────────────────────────────────────

  private apiUrl(path: string): string {
    return `${this.vaultUrl}/api/v1${path}`;
  }

  private headers(): Record<string, string> {
    const hdrs: Record<string, string> = { 'Content-Type': 'application/json' };
    if (this.sessionToken) {
      hdrs['Authorization'] = `Bearer ${this.sessionToken}`;
    }
    return hdrs;
  }

  private async apiFetch<T>(path: string, init?: RequestInit): Promise<T> {
    const resp = await fetch(this.apiUrl(path), {
      ...init,
      headers: { ...this.headers(), ...(init?.headers as Record<string, string> ?? {}) },
    });
    if (!resp.ok) {
      // A 401 outside the login surface means the host expired/revoked the
      // session — drop the local session so the app lands signed-out; the
      // typed AmpError still reaches the caller.  (A 401 from /login or
      // /account/claim is a failed credential attempt and must not clobber a
      // live session.)
      if (resp.status === 401 && this.sessionToken
        && !path.startsWith('/login') && !path.startsWith('/account/claim')) {
        void this.dropSession();
      }
      throw await ampErrorFromResponse(resp);
    }
    if (resp.status === 204) return undefined as T;
    return resp.json();
  }

  /**
   * Encode a channel/attr/itemID path segment: a '/' in a name rides as %2F,
   * which the node decodes within the segment.
   */
  private seg(s: string): string {
    return encodeURIComponent(s);
  }

  private itemsPath(channel: string, attr: string, itemID?: string, suffix?: string): string {
    let path = `/channels/${this.seg(channel)}/attrs/${this.seg(attr)}/items`;
    if (itemID) path += `/${this.seg(itemID)}`;
    if (suffix) path += `/${suffix}`;
    return path;
  }

  /**
   * The planet tag a call rides: an explicit per-call tag wins, else the
   * constructor default; undefined when neither names a planet (the server
   * then resolves the session's bound planet).
   */
  private planetTagFor(explicit?: string): string | undefined {
    const tag = explicit || this.planetTag;
    return tag || undefined;
  }

  private planetQuery(planetTag?: string): string {
    const tag = this.planetTagFor(planetTag);
    return tag ? `?planetTag=${encodeURIComponent(tag)}` : '';
  }

  private mapItem<T>(item: WireItem): T & AmpItemMeta {
    return {
      ...(item.Value as Record<string, unknown>),
      _ItemID: item._ItemID,
      _EditID: item._EditID,
      _FromID: item._FromID,
      _UpdatedAt: item._UpdatedAt,
      _Withdrawn: item._Withdrawn ? wireToWithdrawNote(item._Withdrawn) : undefined,
      _Address: item._Address,
    } as T & AmpItemMeta;
  }

  // ── Auth ──────────────────────────────────────────────────────────

  async getWalletChallenge(address: string): Promise<WalletChallenge> {
    const resp = await fetch(`${this.vaultUrl}/api/v1/login/challenge?address=${encodeURIComponent(address)}`);
    if (!resp.ok) throw await ampErrorFromResponse(resp);
    return resp.json();
  }

  // getDIDChallenge fetches a challenge bound to a DID URI (did:key / did:pkh)
  // for the Scheme="did" login path.  Shares the single-use nonce store with the
  // wallet challenge; a did:pkh:eip155 DID gets the SIWE message, did:key a
  // generic domain-bound one.
  async getDIDChallenge(did: string): Promise<WalletChallenge> {
    const resp = await fetch(`${this.vaultUrl}/api/v1/login/challenge?did=${encodeURIComponent(did)}`);
    if (!resp.ok) throw await ampErrorFromResponse(resp);
    return resp.json();
  }

  async login(credentials: LoginCredentials): Promise<AmpIdentity> {
    const data = await this.apiFetch<WireLoginResponse>('/login', {
      method: 'POST',
      body: JSON.stringify(credentials),
    });
    return this.installSession(data);
  }

  /**
   * Install a freshly-minted session from any Bearer-issuing endpoint (login,
   * password reset, account claim) — the one authoritative install path:
   * token + member in memory, persisted session record, device EncryptKey,
   * listeners, WebSocket.
   */
  private async installSession(data: WireLoginResponse): Promise<AmpIdentity> {
    this.sessionToken = data.SessionToken;
    this.member = {
      ...data.Member,
      PlanetID: data.Member.PlanetID || this.planetTag,
    };

    // Persist the session so a reload rehydrates via restoreSession().
    // Best-effort: a storage failure leaves the session in-memory only
    // rather than failing the login.
    await this.sessionStore.save(this.vaultUrl, {
      SessionToken: data.SessionToken,
      ExpiresAt: data.ExpiresAt,
      Member: this.member,
    }).catch(() => {});

    // Install the member's device-local EncryptKey so seal/open work without
    // an out-of-band setEncryptKey call.  Best-effort: a storage failure leaves
    // BYOK uninstalled (seal/open then throw a clear "no EncryptKey" error)
    // rather than failing the login itself.
    await this.installDeviceEncryptKey(this.member.ID);

    this.authListeners.forEach(cb => cb(this.member));
    this.connectWs();
    return this.member;
  }

  /**
   * Request an email recovery code — POST /api/v1/login/email/recover.
   * Resolves on the server's uniform 202 whether or not the address is bound
   * to a member (the emailed code is the only existence side-channel).
   * Throws AmpError code 'Unsupported' (501) when the host has no email
   * credential store — treat that as "email is off, offer wallet login".
   */
  async recoverEmail(email: string): Promise<void> {
    await this.apiFetch('/login/email/recover', {
      method: 'POST',
      body: JSON.stringify({ Email: email }),
    });
  }

  /**
   * Reset the password with an emailed recovery code — POST
   * /api/v1/login/email/redeem.  Sets the new password and installs the minted
   * session (the reset doubles as a login; no follow-up login() round-trip).
   * A bad/expired/consumed code is a uniform AmpError 401.
   */
  async resetPassword(opts: ResetPasswordOpts): Promise<AmpIdentity> {
    const data = await this.apiFetch<WireLoginResponse>('/login/email/redeem', {
      method: 'POST',
      body: JSON.stringify({ Token: opts.token, NewPassword: opts.newPassword }),
    });
    return this.installSession(data);
  }

  /**
   * Claim a legacy account — POST /api/v1/account/claim (AD-app-forums §8.4).
   * The email-bound activation token authorizes setting the FIRST password on
   * a member with no prior credential; the claim binds email↔MemberID and
   * installs the minted session.  An already-claimed account is AmpError 409
   * 'Conflict' — route the member to sign-in / recovery instead.
   */
  async claimAccount(opts: ClaimAccountOpts): Promise<AmpIdentity> {
    const data = await this.apiFetch<WireLoginResponse>('/account/claim', {
      method: 'POST',
      body: JSON.stringify({
        Email: opts.email,
        Token: opts.token,
        NewPassword: opts.newPassword,
      }),
    });
    return this.installSession(data);
  }

  /**
   * Rehydrate a persisted session on a fresh load: read the stored token,
   * re-validate it against GET /api/v1/session, and restore the authed client
   * (member, device EncryptKey, WebSocket) — the reload path for an SPA.
   * Resolves null when nothing usable is stored or the host rejects the token
   * (the stale record is cleared).  A transport failure rethrows and leaves
   * the record in place for the next attempt, so a flaky network never signs
   * the member out.  Concurrent calls share one in-flight validation.
   */
  restoreSession(): Promise<AmpIdentity | null> {
    if (this.member) {
      return Promise.resolve(this.member);
    }
    if (!this.restorePromise) {
      this.restorePromise = this.restoreSessionNow().finally(() => {
        this.restorePromise = null;
      });
    }
    return this.restorePromise;
  }

  private async restoreSessionNow(): Promise<AmpIdentity | null> {
    let stored: StoredSession | null = null;
    try {
      stored = await this.sessionStore.load(this.vaultUrl);
    } catch {
      return null;   // unreadable storage = no persisted session
    }
    if (!stored?.SessionToken) {
      return null;
    }
    if (stored.ExpiresAt > 0 && stored.ExpiresAt * 1000 <= Date.now()) {
      await this.sessionStore.clear(this.vaultUrl).catch(() => {});
      return null;
    }

    this.sessionToken = stored.SessionToken;
    let sess: AmpSession;
    try {
      sess = await this.fetchSession();
    } catch (err) {
      if (err instanceof AmpError && (err.status === 401 || err.status === 403)) {
        // Rejected token: apiFetch already dropped on 401; cover 403 too.
        if (this.sessionToken) {
          await this.dropSession();
        }
        return null;
      }
      this.sessionToken = null;
      throw err;
    }

    this.member = {
      ...sess.Member,
      PlanetID: sess.Member.PlanetID || this.planetTag,
    };
    // Re-save so the record carries the host's current member + expiry.
    await this.sessionStore.save(this.vaultUrl, {
      SessionToken: stored.SessionToken,
      ExpiresAt: sess.ExpiresAt,
      Member: this.member,
    }).catch(() => {});
    await this.installDeviceEncryptKey(this.member.ID);

    this.authListeners.forEach(cb => cb(this.member));
    this.connectWs();
    return this.member;
  }

  /** GET /api/v1/session — the host-validated session (Member + ExpiresAt).  AmpError(401) when none is bound. */
  fetchSession(): Promise<AmpSession> {
    return this.apiFetch<AmpSession>('/session');
  }

  /** GET /api/v1/me — the authenticated member's record.  AmpError(401) when unauthenticated. */
  me(): Promise<AmpIdentity> {
    return this.apiFetch<AmpIdentity>('/me');
  }

  /**
   * installDeviceEncryptKey resolves (or generates) the member's device-local
   * EncryptKey and installs it on the crypto surface.  A caller that wants to
   * supply its own key (e.g. derived from a wallet) can override afterwards via
   * setEncryptKey.
   */
  private async installDeviceEncryptKey(memberID: string): Promise<void> {
    if (!memberID) {
      return;
    }
    try {
      const keyPair = await resolveDeviceEncryptKey(this.keyStorage, memberID);
      this.crypto.setEncryptKey(keyPair);
    } catch {
      // Leave BYOK uninstalled — seal/open surface the actionable error.
    }
  }

  async logout(): Promise<void> {
    // Clear local secrets FIRST — a slow/hung /logout must not leave the Bearer
    // and the in-memory device key resident for the round-trip.
    const token = this.sessionToken;
    await this.dropSession();
    if (token) {
      await fetch(this.apiUrl('/logout'), {
        method: 'POST',
        headers: { Authorization: `Bearer ${token}` },
      }).catch(() => {});
    }
  }

  /**
   * Sign out everywhere — POST /api/v1/session/revoke.
   * The caller's own Bearer names the subject (no request body) and the revoke
   * is FULL: every outstanding session for the member is invalidated,
   * INCLUDING the one making this call — the response is the last act the
   * presenting Bearer performs.  The local session is dropped on success; a
   * fresh login is required afterward.
   */
  async signOutEverywhere(): Promise<SignOutEverywhereResult> {
    const out = await this.apiFetch<SignOutEverywhereResult>('/session/revoke', { method: 'POST' });
    await this.dropSession();
    return out;
  }

  /**
   * Drop the local session: in-memory secrets synchronously (token, member,
   * device EncryptKey, WebSocket), then the persisted record; notify listeners.
   * The one authoritative clear path — logout and 401 handling both land here.
   */
  private dropSession(): Promise<void> {
    this.sessionToken = null;
    this.member = null;
    this.crypto.setEncryptKey(null);
    this.disconnectWs();
    const cleared = this.sessionStore.clear(this.vaultUrl).catch(() => {});
    this.authListeners.forEach(cb => cb(null));
    return cleared;
  }

  getSession(): AmpIdentity | null {
    return this.member;
  }

  /** The constructor default planet tag ('' = the session's bound planet). */
  get defaultPlanetTag(): string {
    return this.planetTag;
  }

  onAuthChange(callback: (member: AmpIdentity | null) => void): () => void {
    this.authListeners.add(callback);
    return () => { this.authListeners.delete(callback); };
  }

  // ── CRUD ──────────────────────────────────────────────────────────

  async query<T>(
    channel: string,
    attr: string,
    opts?: AmpQueryOpts,
  ): Promise<{ data: (T & AmpItemMeta)[]; hasMore: boolean; next?: string }> {
    // Single-item read.
    if (opts?.itemID) {
      const item = await this.apiFetch<WireItem>(
        this.itemsPath(channel, attr, opts.itemID) + this.planetQuery(opts.planetTag),
      );
      return { data: item ? [this.mapItem<T>(item)] : [], hasMore: false };
    }

    // List read.
    const params = new URLSearchParams();
    if (opts?.limit) params.set('limit', String(opts.limit));
    if (opts?.after) params.set('after', opts.after);
    const planetTag = this.planetTagFor(opts?.planetTag);
    if (planetTag) params.set('planetTag', planetTag);
    const qs = params.toString();
    const out = await this.apiFetch<{ Items: WireItem[]; HasMore: boolean; Next?: string }>(
      this.itemsPath(channel, attr) + (qs ? `?${qs}` : ''),
    );
    return {
      data: (out.Items ?? []).map(item => this.mapItem<T>(item)),
      hasMore: out.HasMore,
      next: out.Next,
    };
  }

  async tx(ops: TxOp[], planetTag?: string): Promise<TxResult[]> {
    const out = await this.apiFetch<{ TxID: string; Results: TxResult[] }>('/tx', {
      method: 'POST',
      body: encodeWireJSON({ Ops: toWireOps(ops), PlanetTag: this.planetTagFor(planetTag) }),
    });
    return out.Results ?? [];
  }

  async invoke(verbURL: string, ops: TxOp[], planetTag?: string): Promise<TxResult[]> {
    // Embedded in the host + the host handles this verb natively → divert so the member's OWN
    // key signs the write (e.g. a self-signed forums reply); reads + other writes stay node-signed.
    if (this.embed?.routes(verbURL)) {
      if (ops.length !== 1) {
        // Typed like every other client failure so a host-embedded consumer's
        // AmpError dispatch still works (the host bridge carries one op per
        // diverted invoke — see SKILL §5.3).
        throw new AmpError(
          0,
          AmpErrorCode.BadRequest,
          `embedded divert of ${verbURL} expects exactly one op, got ${ops.length} — issue one invoke() per op when the host routes this verb`,
        );
      }
      // The host signs with the member's own key and its Commander bases the
      // edit on its own loaded revision; BaseEdit rides the HTTP path only.
      const op = ops[0];
      return this.embed.invoke(verbURL, op.Value, this.planetTagFor(planetTag) ?? '', op.Channel);
    }
    const out = await this.apiFetch<{ TxID: string; Results: TxResult[] }>('/tx', {
      method: 'POST',
      body: encodeWireJSON({ Ops: toWireOps(ops), PlanetTag: this.planetTagFor(planetTag), InvokeURL: verbURL }),
    });
    return out.Results ?? [];
  }

  async create(channel: string, attr: string, value: Record<string, unknown>): Promise<string> {
    const out = await this.apiFetch<{ Results: TxResult[] }>(
      this.itemsPath(channel, attr) + this.planetQuery(),
      { method: 'POST', body: JSON.stringify(value) },
    );
    return out.Results?.[0]?.ItemID ?? '';
  }

  async upsert(channel: string, attr: string, itemID: string, value: Record<string, unknown>): Promise<void> {
    await this.apiFetch(this.itemsPath(channel, attr, itemID) + this.planetQuery(), {
      method: 'PUT',
      body: JSON.stringify(value),
    });
  }

  async remove(channel: string, attr: string, itemID: string): Promise<void> {
    await this.apiFetch(this.itemsPath(channel, attr, itemID) + this.planetQuery(), { method: 'DELETE' });
  }

  async withdraw(channel: string, attr: string, itemID: string, opts: WithdrawOpts): Promise<void> {
    const body = withdrawNoteToWire({
      Reason: opts.reason,
      Rationale: opts.rationale,
      Subject: opts.subject,
      Delegation: opts.delegation,
    });
    await this.apiFetch(this.itemsPath(channel, attr, itemID, 'withdraw') + this.planetQuery(), {
      method: 'POST',
      body: JSON.stringify(body),
    });
  }

  // ── Tag resolution ────────────────────────────────────────────────

  async resolveTag(expr: string): Promise<TagResolution> {
    return this.apiFetch<TagResolution>(`/tag/resolve?expr=${encodeURIComponent(expr)}`);
  }

  async resolveTags(exprs: string[]): Promise<TagResolution[]> {
    const out = await this.apiFetch<{ Results: TagResolution[] }>('/tag/resolve', {
      method: 'POST',
      body: JSON.stringify({ Exprs: exprs }),
    });
    return out.Results ?? [];
  }

  // ── NameService / federation directory (SKILL §4.6) ───────────────

  /**
   * Resolve a registered FQDN to the planet that serves it — POST
   * /api/v1/resolve.  Anonymous (works signed-out): a fresh install or a
   * deep-link source can dial + pin a named planet before it has any session.
   * No record is AmpError 404 'NotFound'.  Never silently follow a
   * non-Verified or Ambiguous TrustState.
   */
  async resolve(fqdn: string): Promise<ResolveResponse> {
    return this.apiFetch<ResolveResponse>('/resolve', {
      method: 'POST',
      body: JSON.stringify({ FQDN: fqdn }),
    });
  }

  /**
   * Ranked best-effort search over the federations the session has joined —
   * POST /api/v1/search.  Bearer: enumeration is membership-gated (the
   * scraping surface), unlike the anonymous single-FQDN resolve().
   */
  async search(query: string, limit?: number): Promise<SearchMatch[]> {
    const body: { Query: string; Limit?: number } = { Query: query };
    if (limit && limit > 0) body.Limit = limit;
    const out = await this.apiFetch<{ Matches: SearchMatch[] }>('/search', {
      method: 'POST',
      body: JSON.stringify(body),
    });
    return out.Matches ?? [];
  }

  /**
   * The peer / parent pointers a federation enumerates for cross-federation
   * forwarding — GET /api/v1/federation/peers?federation=<base32-UID>.
   * Bearer; the federation UID is required (400 without it).
   */
  async federationPeers(federationID: string): Promise<FederationPeerEntry[]> {
    const out = await this.apiFetch<{ Peers: FederationPeerEntry[] }>(
      `/federation/peers?federation=${encodeURIComponent(federationID)}`,
    );
    return out.Peers ?? [];
  }

  // ── Brand (read-only substrate identity — SKILL §10) ──────────────

  /**
   * Read a planet's substrate Brand off its head-node anchor via the standard
   * items rail, surfacing NamedBy + the resolver's TrustState verdict on the
   * Brand's claimed AppDomain (resolved via resolve(); 'Unchecked' when no
   * domain is claimed or no federation names it).  Resolves null when the
   * planet carries no Brand (a naked home planet).  Display-only by rule:
   * the Brand is admin-mutable and never a source of app behavior.
   */
  async getBrand(planetTag?: string): Promise<PlanetBrand | null> {
    let item: WireItem;
    try {
      item = await this.apiFetch<WireItem>(
        this.itemsPath(HEAD_NODE_CHANNEL, BRAND_ATTR, BRAND_ITEM_ID) + this.planetQuery(planetTag),
      );
    } catch (err) {
      if (err instanceof AmpError && err.status === 404) {
        return null;   // no Brand authored on this planet
      }
      throw err;
    }

    const brand = (item?.Value ?? {}) as Brand;
    const namedBy = brand.Identity?.NamedBy?.UID ?? '';
    let trustState: TrustState = 'Unchecked';
    let resolution: ResolveResponse | undefined;
    const domain = brand.Identity?.AppDomain ?? '';
    if (domain) {
      try {
        resolution = await this.resolve(domain);
        trustState = resolution.TrustState;
      } catch (err) {
        if (!(err instanceof AmpError && err.status === 404)) {
          throw err;
        }
        // No federation names the claimed domain — the cold 'Unchecked' verdict stands.
      }
    }
    return { brand, namedBy, trustState, resolution };
  }

  // ── Media ─────────────────────────────────────────────────────────

  async upload(file: File, channel: string, opts?: UploadOpts): Promise<BlobRef> {
    const chunkSize = this.chunkBytesUnderCap(opts?.chunkSize && opts.chunkSize > 0 ? opts.chunkSize : DefaultUploadChunkBytes);
    const chunked = opts?.chunked ?? file.size > chunkSize;
    if (chunked) {
      return this.uploadChunked(file, channel, chunkSize, opts);
    }
    const form = new FormData();
    form.append('file', file);
    this.appendPlanetTag(form, opts);
    this.appendPlacement(form, channel, opts);
    this.appendMetadata(form, opts);
    let resp: Response;
    try {
      resp = await this.postForm('/upload', form);
    } catch (err) {
      // Past the server's per-request cap (now learned): the same file rides
      // the chunk door under it, unless the caller pinned single-POST.
      if (err instanceof AmpError && err.status === 413 && opts?.chunked !== false && this.uploadMaxBytes !== null) {
        return this.uploadChunked(file, channel, this.chunkBytesUnderCap(chunkSize), opts);
      }
      throw err;
    }
    opts?.onProgress?.(100);
    return resp.json();
  }

  /** Per-request body cap advertised by the server (UploadMaxBytesHeader); null until an upload-door response is seen. */
  private uploadMaxBytes: number | null = null;

  private noteUploadCap(resp: Response): void {
    const advertised = Number(resp.headers.get(UploadMaxBytesHeader));
    if (Number.isFinite(advertised) && advertised > 0) this.uploadMaxBytes = advertised;
  }

  /** chunkSize clamped so chunk + multipart envelope fit the learned cap. */
  private chunkBytesUnderCap(chunkSize: number): number {
    if (this.uploadMaxBytes === null) return chunkSize;
    return Math.max(1, Math.min(chunkSize, this.uploadMaxBytes - UploadChunkHeadroomBytes));
  }

  /**
   * The chunked path (POST /api/v1/upload/chunk, SKILL §4.4): the file
   * streams in strictly sequential chunks under one client-chosen uploadID —
   * one request in flight, each chunk sent after the previous ack — and the
   * final chunk (complete=1, file part named after the file so the server
   * infers ContentType) seals the assembly into the blob pipeline, answering
   * the same Tag /upload returns.  Progress ticks once per ack from the
   * server's cumulative received count.  A chunk past the server's
   * per-request cap is refused 413 with the cap advertised: the same index is
   * re-sent under it (the refusal touched no server state) and the rest of
   * the file re-chunks at the clamped size.  Any other refused chunk (409
   * out-of-order, 404 unknown upload, 401, 507 CapReached — the planet's
   * storage cap, 403 a placement the member may not write, the upload
   * dropped server-side) throws; the server sweeps an abandoned upload after
   * its idle TTL.  planetTag, channel and attr ride every chunk: the first
   * names the planet the server reserves the spill on, and the node judges
   * the cell's placement before a chunk's bytes spill.  v1: no resume, no
   * parallel chunks.
   */
  private async uploadChunked(
    file: File, channel: string, chunkSize: number, opts?: UploadOpts,
  ): Promise<BlobRef> {
    const uploadID = newUploadID();
    let offset = 0;
    let index = 0;
    for (;;) {
      const end = Math.min(offset + chunkSize, file.size);
      const last = end >= file.size;
      const form = new FormData();
      form.append('uploadID', uploadID);
      form.append('index', String(index));
      form.append('file', file.slice(offset, end), file.name);
      this.appendPlanetTag(form, opts);
      this.appendPlacement(form, channel, opts);
      if (last) {
        form.append('complete', '1');
        this.appendMetadata(form, opts);
      }

      let resp: Response;
      try {
        resp = await this.postForm('/upload/chunk', form);
      } catch (err) {
        const clamped = this.chunkBytesUnderCap(chunkSize);
        if (err instanceof AmpError && err.status === 413 && clamped < chunkSize) {
          chunkSize = clamped;
          continue; // same index, under the advertised cap
        }
        throw err;
      }
      if (last) {
        opts?.onProgress?.(100);
        return resp.json();
      }
      const ack = (await resp.json()) as WireChunkAck;
      if (ack.uploadID !== uploadID || ack.index !== index) {
        throw new AmpError(resp.status, AmpErrorCode.Conflict,
          `chunk ${index} of upload ${uploadID}: ack names chunk ${ack.index} of ${ack.uploadID}`);
      }
      opts?.onProgress?.(Math.floor(ack.received * 100 / file.size));
      offset = end;
      index++;
    }
  }

  /**
   * The BlobRef cell's placement (SKILL §4.4): channel + attr, on every upload
   * request, each chunk included.
   */
  private appendPlacement(form: FormData, channel: string, opts?: UploadOpts): void {
    form.append('channel', channel);
    if (opts?.attr) form.append('attr', opts.attr);
  }

  /** The reserved metadata field: /upload, and the sealing chunk only. */
  private appendMetadata(form: FormData, opts?: UploadOpts): void {
    if (opts?.metadata) form.append('metadata', JSON.stringify(opts.metadata));
  }

  private appendPlanetTag(form: FormData, opts?: UploadOpts): void {
    const planetTag = this.planetTagFor(opts?.planetTag);
    if (planetTag) form.append('planetTag', planetTag);
  }

  /**
   * POST a multipart form (no Content-Type header — the runtime sets the
   * boundary).  Non-2xx throws the typed AmpError; a 401 drops the local
   * session, the apiFetch policy.
   */
  private async postForm(path: string, form: FormData): Promise<Response> {
    const hdrs: Record<string, string> = {};
    if (this.sessionToken) {
      hdrs['Authorization'] = `Bearer ${this.sessionToken}`;
    }
    const resp = await fetch(this.apiUrl(path), { method: 'POST', headers: hdrs, body: form });
    this.noteUploadCap(resp); // the cap rides refusals too
    if (!resp.ok) {
      if (resp.status === 401 && this.sessionToken) {
        void this.dropSession();
      }
      throw await ampErrorFromResponse(resp);
    }
    return resp;
  }

  /**
   * A member's uploads node on a planet (GET /api/v1/uploads/node, SKILL
   * §4.4): the channel default upload cells sit on, which only the node
   * derives.  No member = the identity the session authors as on the planet;
   * no planetTag = the client's planet.  A call naming both needs no session.
   * An answer is kept per (planetTag, member) while the session stands.
   */
  async uploadsNode(planetTag?: string, member?: string): Promise<UploadsNodeResponse> {
    const token = this.sessionToken;
    if (this.uploadsNodesToken !== token) {
      this.uploadsNodes.clear();
      this.uploadsNodesToken = token;
    }
    const planet = this.planetTagFor(planetTag) ?? '';
    const key = `${planet}|${member ?? ''}`;
    const held = this.uploadsNodes.get(key);
    if (held) return held;
    const query = new URLSearchParams();
    if (planet) query.set('planetTag', planet);
    if (member) query.set('member', member);
    const text = query.toString();
    const answer = await this.apiFetch<UploadsNodeResponse>(`/uploads/node${text ? `?${text}` : ''}`);
    if (token === this.sessionToken) this.uploadsNodes.set(key, answer);
    return answer;
  }

  // resolveMedia answers the server's Tag whole; its URI is the stream URL
  // WITH the media token a member resolve carries (/www/{UID}.{ext}?t=…) —
  // opaque, host-relative, valid for the token lifetime and the session's
  // generation.  Nothing here rebuilds it.  The cell — the argument, else the
  // BlobRef's own Cell (the one the upload wrote) — names the BlobRef cell (a
  // packed Address) the node completes a sealed blob's ref from, so the blob
  // resolves on any node holding the cell; an empty one is not
  // sent and the resolve is Tag-only (an empty Cell would reach the node as a
  // zero Address, which names no cell and refuses).  The Tag goes without its
  // Cell key: the node reads the cell from the request's Cell.
  async resolveMedia(blob: BlobRef, planetTag?: string, cell?: Address): Promise<BlobRef> {
    const { Cell: ownCell, ...blobTag } = blob;
    const named = cell ?? ownCell;
    return this.apiFetch<BlobRef>('/media/resolve', {
      method: 'POST',
      body: JSON.stringify({
        Blob: blobTag,
        PlanetTag: this.planetTagFor(planetTag),
        ...(named ? { Cell: named } : {}),
      }),
    });
  }

  // ── Invites ───────────────────────────────────────────────────────

  // issueInvite mints an invite on a planet the session administers.  Omit
  // maxRedemptions (or 0) for a single-use pre-minted slot; set it for a
  // multi-use self-mint policy.  Returns the invite ID + its universal-URL text
  // (deliver the URL and the passphrase over separate channels).  Bearer.
  async issueInvite(opts: InviteIssueOpts): Promise<InviteIssueResult> {
    return this.apiFetch<InviteIssueResult>('/invite/issue', {
      method: 'POST',
      body: JSON.stringify({
        Planet: opts.planet,
        Passphrase: opts.passphrase,
        MaxRedemptions: opts.maxRedemptions ?? 0,
        Access: opts.access ?? '',
        ExpiresAt: opts.expiresAt ?? 0,
        VaultAddrs: opts.vaultAddrs ?? [],
      }),
    });
  }

  // joinWithInvite joins the planet a sealed invite names (its universal URL or
  // amp-base32 body), minting this member's keys host-side.  Bearer; the
  // passphrase arrives out-of-band and the token is inert without it.
  // A Pending response awaits admission; its TxID names the journaled request.
  // Repeat calls create fresh requests, so retry only an AmpError whose
  // `retryable` is true (NotReady / RateLimited, after `retryAfter` seconds);
  // an error carrying `txID` journaled a request before failing — wait on it.
  async joinWithInvite(opts: JoinWithInviteOpts): Promise<JoinWithInviteResult> {
    return this.apiFetch<JoinWithInviteResult>('/invite/accept', {
      method: 'POST',
      body: JSON.stringify({ InviteText: opts.inviteText, Passphrase: opts.passphrase }),
    });
  }

  // revokeInvite terminally revokes an invite's policy (reissue rather than
  // un-revoke).  Set rotate to also rotate the planet epoch, retiring the
  // token-held key (a founder whose key the node holds).  Bearer.
  async revokeInvite(opts: InviteRevokeOpts): Promise<void> {
    await this.apiFetch<InviteListResult>('/invite/revoke', {
      method: 'POST',
      body: JSON.stringify({
        Planet: opts.planet,
        InviteID: opts.inviteId ?? '',
        InviteText: opts.inviteText ?? '',
        Rotate: opts.rotate ?? false,
      }),
    });
  }

  // listInvites returns a planet's invite policies with their rank-adjudicated
  // redemption ledgers.  Bearer.
  async listInvites(planet: string): Promise<InviteListResult> {
    return this.apiFetch<InviteListResult>(
      `/invite/list?planet=${encodeURIComponent(planet)}`,
      { method: 'GET' },
    );
  }

  // ── WebSocket subscriptions ───────────────────────────────────────

  subscribe(
    channel: string,
    attr: string,
    callback: (event: SubscriptionEvent) => void,
  ): () => void {
    const key = `${channel}:${attr}`;
    let subs = this.wsSubscriptions.get(key);
    if (!subs) {
      subs = new Set();
      this.wsSubscriptions.set(key, subs);
    }
    subs.add(callback);
    this.wsSend({ Type: 'subscribe', Channel: channel, Attr: attr });

    return () => {
      subs!.delete(callback);
      if (subs!.size === 0) {
        this.wsSubscriptions.delete(key);
        this.wsSend({ Type: 'unsubscribe', Channel: channel, Attr: attr });
      }
    };
  }

  // ── WebSocket internals ───────────────────────────────────────────

  private connectWs(): void {
    if (this.ws) return;
    // No WebSocket in SSR / non-browser hosts — REST stays usable; live
    // subscriptions resume on a client that has one.
    if (typeof WebSocket === 'undefined') return;

    const secure = this.vaultUrl.startsWith('https');
    const host = this.vaultUrl.replace(/^https?:\/\//, '');
    // The Bearer rides the WS URL query (browsers can't set headers on the
    // upgrade), so a cleartext ws:// would leak it on the wire and into proxy
    // logs.  Refuse unless the host is loopback (local dev over http is fine).
    const isLocal = /^(localhost|127\.0\.0\.1|\[::1\])(:|$)/.test(host);
    if (!secure && !isLocal) {
      throw new AmpError(
        0,
        AmpErrorCode.BadRequest,
        `refusing insecure WebSocket to ${host}: the session token would travel in cleartext — use https:// (wss://)`,
      );
    }
    const protocol = secure ? 'wss' : 'ws';
    const url = `${protocol}://${host}/ws?token=${encodeURIComponent(this.sessionToken ?? '')}`;

    this.ws = new WebSocket(url);

    this.ws.onopen = () => {
      const isReconnect = this.wsWasOpen;
      this.wsWasOpen = true;
      for (const key of this.wsSubscriptions.keys()) {
        const [channel, attr] = key.split(':');
        this.wsSend({ Type: 'subscribe', Channel: channel, Attr: attr });
      }
      if (isReconnect) {
        // Frames pushed during the outage are lost (no server-side resume
        // cursor).  Synthesize a reconnect event so every subscriber refetches
        // instead of serving a silently-stale cache.
        for (const subs of this.wsSubscriptions.values()) {
          subs.forEach(cb => cb({ type: 'reconnect' }));
        }
      }
    };

    this.ws.onmessage = (evt) => {
      let frame: WireSubscribeFrame;
      try {
        frame = JSON.parse(evt.data as string);
      } catch {
        return;
      }
      const event = frameToEvent(frame);
      if (!event) return;
      const subs = this.wsSubscriptions.get(`${frame.Channel}:${frame.Attr}`);
      if (subs) subs.forEach(cb => cb(event));
    };

    this.ws.onclose = () => {
      this.ws = null;
      if (this.sessionToken) {
        this.wsReconnectTimer = setTimeout(() => this.connectWs(), 3000);
      }
    };

    this.ws.onerror = () => {
      this.ws?.close();
    };
  }

  private disconnectWs(): void {
    this.wsWasOpen = false;
    if (this.wsReconnectTimer) {
      clearTimeout(this.wsReconnectTimer);
      this.wsReconnectTimer = null;
    }
    if (this.ws) {
      this.ws.close();
      this.ws = null;
    }
  }

  private wsSend(msg: Record<string, unknown>): void {
    if (this.ws?.readyState === WebSocket.OPEN) {
      this.ws.send(JSON.stringify(msg));
    }
  }

  // ── Sealed-box BYOK ───────────────────────────────────────────────

  // login() auto-installs the member's device-local EncryptKey, so seal/open
  // work without calling this.  Use it only to override with a key sourced
  // elsewhere (e.g. derived from a wallet), or pass null to clear.
  setEncryptKey(keyPair: KeyPair | null): void {
    this.crypto.setEncryptKey(keyPair);
  }

  seal(plaintext: Uint8Array): Promise<Uint8Array> {
    return this.crypto.seal(plaintext);
  }

  open(sealed: Uint8Array): Promise<Uint8Array> {
    return this.crypto.open(sealed);
  }

  // The installed EncryptKey's public ref, or null when BYOK isn't installed
  // (seal/open would then throw).  Gate a must-be-sealed write on this rather
  // than catching seal()'s throw and silently falling back to plaintext.
  getEncryptPub(): PubKeyRef | null {
    return this.crypto.getEncryptPub();
  }
}

/** Wire-shape WithdrawNote (PascalCase; base32 UID strings). */
interface WireWithdrawNote {
  Reason?: WithdrawReason;
  Rationale?: string;
  WithdrawnAt?: string;
  WithdrawnBy?: string;  // base32 member UID
  Subject?: string;      // base32 member UID
  Delegation?: string;   // amp.Address packed base32
}

/** Wire-shape SubscribeFrame (PascalCase). */
interface WireSubscribeFrame {
  Type: string;
  Channel?: string;
  Attr?: string;
  ItemID?: string;
  EditID?: string;
  FromID?: string;
  Value?: Record<string, unknown>;
  UpdatedAt?: string;
  Withdraw?: WireWithdrawNote;
  Error?: string;
}

/** Decode a flat webapi.SubscribeFrame into a typed SubscriptionEvent. */
function frameToEvent(frame: WireSubscribeFrame): SubscriptionEvent | null {
  // An error frame carries no ItemID — surface it before the data-frame guard so
  // a rejected subscribe reaches its (channel, attr) subscribers.
  if (frame.Type === 'error') {
    return { type: 'error', Channel: frame.Channel, Attr: frame.Attr, Error: frame.Error ?? 'subscription error' };
  }
  if (!frame.ItemID) return null;
  switch (frame.Type) {
    case 'update':
      return {
        type: 'update',
        ItemID: frame.ItemID,
        Value: frame.Value ?? {},
        EditID: frame.EditID ?? '',
        FromID: frame.FromID ?? '',
        UpdatedAt: frame.UpdatedAt,
      };
    case 'delete':
      return { type: 'delete', ItemID: frame.ItemID, EditID: frame.EditID, FromID: frame.FromID };
    case 'withdraw':
      return {
        type: 'withdraw',
        ItemID: frame.ItemID,
        EditID: frame.EditID,
        FromID: frame.FromID,
        Withdraw: wireToWithdrawNote(frame.Withdraw),
      };
    default:
      return null;
  }
}

/** Translate a wire WithdrawNote into the SDK shape (base32 UID strings). */
function wireToWithdrawNote(w: WireWithdrawNote | undefined): WithdrawNote {
  return {
    // The server always stamps a Reason on a stored withdraw, so this fallback is
    // unreachable in practice; it only satisfies the required field on decode.
    Reason: w?.Reason ?? 'Retracted',
    Rationale: w?.Rationale,
    WithdrawnAt: w?.WithdrawnAt,
    WithdrawnBy: w?.WithdrawnBy || undefined,
    Subject: w?.Subject || undefined,
    Delegation: w?.Delegation || undefined,
  };
}

/** Translate an SDK WithdrawNote into the wire shape. */
function withdrawNoteToWire(note: WithdrawNote): Record<string, unknown> {
  const out: Record<string, unknown> = { Reason: note.Reason };
  if (note.Rationale) out.Rationale = note.Rationale;
  if (note.Subject) out.Subject = note.Subject;
  if (note.Delegation) out.Delegation = note.Delegation;
  return out;
}
