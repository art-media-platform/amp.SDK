/**
 * AmpAdapter is the interface the hooks call — never `fetch` directly.
 *
 * AmpWebClient is the one shipped implementation: it speaks the `ampd`
 * `app.www` wire contract (amp.SDK/amp/webapi).
 */

import type { KeyPair, PubKeyRef } from './crypto/types.js';
import type {
  Address,
  AmpItemMeta,
  AmpIdentity,
  AmpQueryOpts,
  AmpSession,
  BlobRef,
  ClaimAccountOpts,
  FederationPeerEntry,
  JoinWithInviteOpts,
  JoinWithInviteResult,
  InviteIssueOpts,
  InviteIssueResult,
  InviteListResult,
  InviteRevokeOpts,
  LoginCredentials,
  PlanetBrand,
  ResetPasswordOpts,
  ResolveResponse,
  SearchMatch,
  SignOutEverywhereResult,
  SubscriptionEvent,
  TagResolution,
  TxOp,
  TxResult,
  UploadOpts,
  UploadsNodeResponse,
  WalletChallenge,
  WithdrawOpts,
} from './types.js';

export interface AmpAdapter {
  /**
   * The adapter's default planet tag ('' / absent = the session's bound
   * planet).  Hooks compare a per-call planetTag against this to detect a
   * cross-planet read, whose rows must not merge session-planet WS events
   * (subscriptions always bind the session planet — SKILL §4.5).
   */
  readonly defaultPlanetTag?: string;

  // ── Auth ──────────────────────────────────────────────────────────

  login(credentials: LoginCredentials): Promise<AmpIdentity>;
  logout(): Promise<void>;

  /**
   * Sign out everywhere — POST /api/v1/session/revoke.
   * FULL revoke including the calling session; the local session drops on
   * success and a fresh login is required afterward.
   */
  signOutEverywhere(): Promise<SignOutEverywhereResult>;

  /** The locally-held member (sync, no I/O) — null on a fresh load until restoreSession(). */
  getSession(): AmpIdentity | null;

  /**
   * Rehydrate a persisted session on a fresh load, re-validated against the
   * host; resolves the member, or null when signed out (AmpProvider calls
   * this on mount so a reload lands authenticated).
   */
  restoreSession(): Promise<AmpIdentity | null>;

  /** GET /api/v1/session — host-validated session state.  AmpError(401) when none is bound. */
  fetchSession(): Promise<AmpSession>;

  /** GET /api/v1/me — the authenticated member's record.  AmpError(401) when unauthenticated. */
  me(): Promise<AmpIdentity>;

  /** Subscribe to auth state changes; returns unsubscribe function. */
  onAuthChange(callback: (member: AmpIdentity | null) => void): () => void;

  /** Fetch the EIP-4361 (SIWE) challenge for `address` to sign before login(scheme:'wallet'). */
  getWalletChallenge(address: string): Promise<WalletChallenge>;

  /** Fetch the challenge bound to a DID URI to sign before login(scheme:'did'). */
  getDIDChallenge(did: string): Promise<WalletChallenge>;

  /**
   * Request an email recovery code — resolves on the uniform 202 whether or
   * not the address is known (no existence oracle).  AmpError('Unsupported')
   * when the host has no email credential store: fall back to wallet login.
   */
  recoverEmail(email: string): Promise<void>;

  /** Reset the password with an emailed recovery code — mints the session (doubles as login). */
  resetPassword(opts: ResetPasswordOpts): Promise<AmpIdentity>;

  /** Claim a legacy account via its emailed activation token (AD-app-forums §8.4) — first password + session. */
  claimAccount(opts: ClaimAccountOpts): Promise<AmpIdentity>;

  // ── CRUD ──────────────────────────────────────────────────────────

  query<T>(
    channel: string,
    attr: string,
    opts?: AmpQueryOpts,
  ): Promise<{ data: (T & AmpItemMeta)[]; hasMore: boolean; next?: string }>;

  /** Canonical batched write — one TxMsg, N ops, one signature. */
  tx(ops: TxOp[], planetTag?: string): Promise<TxResult[]>;

  /**
   * Invoke an app verb: route the ops to the named verb URL's handler instead of
   * the cabinet, carrying the session member as the authoring caller.  The app
   * reads the ops as RPC arguments and authors any durable writes itself
   * (with a node-held key).  Form: "amp://~/{app}/{verb}" (e.g. "amp://~/forums/post").
   */
  invoke(verbURL: string, ops: TxOp[], planetTag?: string): Promise<TxResult[]>;

  create(channel: string, attr: string, value: Record<string, unknown>): Promise<string>;
  upsert(channel: string, attr: string, itemID: string, value: Record<string, unknown>): Promise<void>;
  remove(channel: string, attr: string, itemID: string): Promise<void>;
  withdraw(channel: string, attr: string, itemID: string, opts: WithdrawOpts): Promise<void>;

  // ── Tag resolution (server canonization) ──────────────────────────

  resolveTag(expr: string): Promise<TagResolution>;
  resolveTags(exprs: string[]): Promise<TagResolution[]>;

  // ── NameService / federation directory (SKILL §4.6) ───────────────

  /** Resolve a registered FQDN to its planet (anonymous; AmpError 404 = no record).  Never silently follow a non-Verified TrustState. */
  resolve(fqdn: string): Promise<ResolveResponse>;

  /** Ranked search over the session's joined federations (Bearer; membership-gated enumeration). */
  search(query: string, limit?: number): Promise<SearchMatch[]>;

  /** A federation's peer / parent pointers for cross-federation forwarding (Bearer; UID required). */
  federationPeers(federationID: string): Promise<FederationPeerEntry[]>;

  // ── Brand (read-only substrate identity — SKILL §10) ──────────────

  /** A planet's substrate Brand + NamedBy + the resolver's TrustState verdict on its claimed AppDomain; null = no Brand authored.  Display-only. */
  getBrand(planetTag?: string): Promise<PlanetBrand | null>;

  // ── Media ─────────────────────────────────────────────────────────

  /** Store a blob; a file larger than one chunk rides the sequential chunk door (UploadOpts.chunked / chunkSize).  Progress ticks per chunk ack. */
  upload(file: File, channel: string, opts?: UploadOpts): Promise<BlobRef>;

  /** A member's uploads node on a planet, as the node answers it (GET /api/v1/uploads/node): the channel default upload
   *  cells sit on.  No member = the identity the session authors as there; no planetTag = the client's planet.  Naming
   *  both needs no session.  The client derives no node and the retired `uploads/<member>` channel answers 400. */
  uploadsNode(planetTag?: string, member?: string): Promise<UploadsNodeResponse>;

  /** Caller-carries-the-Tag resolve: BlobRef → BlobRef with URI (stream URL) set.
   *  The URI is opaque — a member resolve answers /www/{UID}.{ext}?t=<media token>,
   *  the credential the media plane checks; carry it verbatim, never rebuild it.
   *  Pass planetTag to resolve a blob on another planet (e.g. an anonymous public share).
   *  The request's cell is `cell`, else `blob.Cell` (the BlobRef cell its upload wrote): an
   *  implementation applies that default, since the node reads the cell from the request's
   *  Cell, never from the Tag.  A sealed blob resolves only by its BlobRef cell, on every
   *  node — the node completes the ref from the cell under your keys. */
  resolveMedia(blob: BlobRef, planetTag?: string, cell?: Address): Promise<BlobRef>;

  // ── Federation invites ────────────────────────────────────────────
  // Member-session tier (planet-admin Bearer for issue/revoke/list) — NOT the
  // node-operator tier, which deliberately has no client binding (SKILL §12).

  /** Mint a sealed invite on a planet the session administers (SKILL §4.7). */
  issueInvite(opts: InviteIssueOpts): Promise<InviteIssueResult>;

  /** Join the federation planet a sealed invite names (universal URL or bare amp-base32 body; Bearer; see SKILL §4.7). */
  joinWithInvite(opts: JoinWithInviteOpts): Promise<JoinWithInviteResult>;

  /** Terminally revoke an invite policy (reissue rather than re-arm). */
  revokeInvite(opts: InviteRevokeOpts): Promise<void>;

  /** A planet's invite policies with their rank-adjudicated redemption state. */
  listInvites(planet: string): Promise<InviteListResult>;

  // ── Subscriptions ─────────────────────────────────────────────────

  /** Subscribe to live changes on a channel+attr; returns unsubscribe function. */
  subscribe(
    channel: string,
    attr: string,
    callback: (event: SubscriptionEvent) => void,
  ): () => void;

  // ── Sealed-box BYOK ───────────────────────────────────────────────

  /**
   * Override the auto-installed device EncryptKey (login installs one), or
   * pass null to clear.  seal/open work after login without calling this.
   */
  setEncryptKey(keyPair: KeyPair | null): void;

  /** Seal plaintext to the session member as a sealed box (anonymous-sender). */
  seal(plaintext: Uint8Array): Promise<Uint8Array>;

  /** Open sealed bytes with the session member's EncryptKey. */
  open(sealed: Uint8Array): Promise<Uint8Array>;

  /** The installed EncryptKey's public ref, or null when BYOK isn't installed. */
  getEncryptPub(): PubKeyRef | null;
}
