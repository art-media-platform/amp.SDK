/**
 * Wire-freeze drift guard — TypeScript side.
 *
 * Asserts the SAME golden fixtures the Go side round-trips
 * (amp.SDK/amp/webapi/testdata/*.json, guarded by amp/webapi/drift_test.go).
 * The Go structs are the wire spec; the shape tables below hand-list each
 * shape's keys AS GO DEFINES THEM — that hand-listing IS the drift guard,
 * since TS interfaces don't exist at runtime.  When a TS declaration in
 * types.ts disagrees with a table below, the TS side must move (Go is the
 * server); each known disagreement is flagged with a DRIFT note.
 *
 * Per fixture entry: required keys (Go fields without omitempty/omitzero)
 * must be present, and every present key must be known (required ∪ optional).
 * Nested wire objects are checked recursively.
 *
 * Tag/const VOCABULARY is not hand-mirrored: src/generated/*.ts compiles from
 * the same .consts.sdl sources as Go/C# (`make generate`), and the canary +
 * kit-UID cases at the bottom assert the generated identities byte-for-byte.
 */

import { existsSync, readFileSync, readdirSync } from 'node:fs';
import { dirname, join, relative } from 'node:path';
import { fileURLToPath } from 'node:url';
import { describe, expect, it } from 'vitest';

import { AmpAdminClient } from './admin.js';
import { CryptoKitID } from './crypto/types.js';
import { Attr, Session, type UID } from './generated/amp.std.consts.js';
import { Crypto } from './generated/safe.consts.js';
import { AmpWebClient } from './web-client.js';
import type { AccessLevel, InvitePolicyEntry, TrustState, WithdrawReason } from './types.js';

// Fixture root, probed for both views this file ships in: the amp.SDK repo
// (amp/webapi/testdata) and the AMP Web Kit bundle (pack.sh stages the same
// fixtures at webapi/testdata).
const HERE = dirname(fileURLToPath(import.meta.url));
const TESTDATA_CANDIDATES = [
  join(HERE, '..', '..', 'amp', 'webapi', 'testdata'),
  join(HERE, '..', 'webapi', 'testdata'),
];
const testdataDir = TESTDATA_CANDIDATES.find(dir => existsSync(dir)) ?? '';
if (!testdataDir) {
  throw new Error(
    `wire-contract fixtures not found; looked in:\n  ${TESTDATA_CANDIDATES.join('\n  ')}`,
  );
}

function loadFixture(file: string): Record<string, unknown> {
  return JSON.parse(readFileSync(join(testdataDir, file), 'utf8'));
}

// ── Shape tables (the GO wire spec, hand-listed) ─────────────────────

interface ShapeSpec {
  required: readonly string[];
  optional?: readonly string[];
  /** wire-object sub-shapes by key; arrays are checked element-wise */
  nested?: Record<string, string>;
}

const SHAPES: Record<string, ShapeSpec> = {
  // types.ts LoginCredentials DELIBERATELY omits the optional PlanetTag the
  // Go shape accepts: the TS client performs no login-planet bind — the
  // constructor planetTag rides each call instead, and the server stays sole
  // authority on planet resolution.
  LoginRequest: {
    required: ['Scheme'],
    optional: ['Address', 'Signature', 'Nonce', 'Email', 'Password',
      'MemberToken', 'ChallengeResponse', 'DID', 'PlanetTag'],
  },
  // types.ts WalletChallenge mirrors this shape (ExpiresAt? optional both ways).
  ChallengeResponse: {
    required: ['Nonce', 'Message'],
    optional: ['ExpiresAt'],
  },
  LoginResponse: {
    required: ['SessionToken', 'ExpiresAt', 'Member'],
    nested: { Member: 'AmpIdentity' },
  },
  // DisplayName is optional on the wire (Go omitempty; types.ts matches).
  // Go is the spec — DisplayName is optional here; types.ts should follow.
  AmpIdentity: {
    required: ['ID', 'PlanetID'],
    optional: ['DisplayName', 'Email', 'Kind', 'Address'],
  },
  SessionResponse: {
    required: ['Member', 'ExpiresAt'],
    nested: { Member: 'AmpIdentity' },
  },
  // Sign out everywhere — bound as AmpWebClient.signOutEverywhere() (types.ts
  // SignOutEverywhereResult): POST /api/v1/session/revoke, own Bearer, no body,
  // full revoke including the calling session.
  SessionRevokeResponse: { required: ['MemberID', 'Dropped'] },
  // Operator sibling's request (POST /api/v1/admin/session/revoke) — operator
  // tier, no browser binding (see the OPERATOR_GO_ONLY manifest below).
  SessionRevokeRequest: {
    required: [],
    optional: ['Address', 'MemberID'],
  },
  EmailCredential: {
    required: [],
    optional: ['Email', 'Password', 'Token', 'NewPassword', 'PlanetTag'],
  },
  EmailIssueResponse: { required: ['MemberID', 'Email'] },
  ErrorResponse: { required: ['Code', 'Message'], optional: ['TxID'] },

  WithdrawNote: {
    required: ['Reason'],
    optional: ['Rationale', 'Subject', 'Delegation', 'WithdrawnAt', 'WithdrawnBy'],
  },
  TxOp: {
    required: ['Kind', 'Channel', 'Attr'],
    optional: ['ItemID', 'Value', 'Withdraw'],
    nested: { Withdraw: 'WithdrawNote' },
  },
  TxRequest: {
    required: ['Ops'],
    optional: ['PlanetTag', 'InvokeURL'],
    nested: { Ops: 'TxOp' },
  },
  TxOpResult: { required: ['ItemID', 'EditID'], optional: ['Error'] },
  TxResponse: {
    required: ['TxID', 'Results'],
    nested: { Results: 'TxOpResult' },
  },
  Item: {
    required: ['_ItemID', '_EditID', '_FromID', '_UpdatedAt', 'Value'],
    optional: ['_Withdrawn', '_Address'],
    nested: { _Withdrawn: 'WithdrawNote' },
  },
  ListResponse: {
    required: ['Items', 'HasMore'],
    optional: ['Next'],
    nested: { Items: 'Item' },
  },

  SubscribeFrame: {
    required: ['Type'],
    optional: ['Channel', 'Attr', 'ItemID', 'EditID', 'FromID', 'Value',
      'UpdatedAt', 'Withdraw', 'Error'],
    nested: { Withdraw: 'WithdrawNote' },
  },

  // NOTE: no TS interface models EditEntry / EditChainResponse yet (the SDK
  // has no edit-chain API); these assert the Go shape so the fixture stays
  // honest for the client that adds it.
  EditEntry: {
    required: ['EditID', 'CommitTx', 'Author', 'CommittedAt', 'Op'],
    optional: ['Withdraw', 'Body'],
    nested: { Withdraw: 'WithdrawNote' },
  },
  EditChainResponse: {
    required: ['Edits'],
    optional: ['Original'],
    nested: { Original: 'Item', Edits: 'EditEntry' },
  },

  InviteIssueRequest: {
    required: ['Planet', 'Passphrase'],
    optional: ['MaxRedemptions', 'Access', 'ExpiresAt', 'VaultAddrs'],
  },
  InviteIssueResponse: { required: ['PlanetID', 'InviteID', 'InviteText'] },
  InviteAcceptRequest: { required: ['InviteText', 'Passphrase'] },
  InviteAcceptResponse: { required: ['PlanetID', 'MemberID', 'InviteID', 'JoinState', 'RedeemedAt', 'TxID'] },
  InviteRevokeRequest: {
    required: ['Planet'],
    optional: ['InviteID', 'InviteText', 'Rotate'],
  },
  InviteListResponse: {
    required: ['Policies'],
    nested: { Policies: 'InvitePolicyEntry' },
  },
  InvitePolicyEntry: {
    required: ['InviteID', 'MaxRedemptions', 'Status', 'Admitted'],
    optional: ['GrantedAccess', 'ExpiresAt', 'Redemptions'],
    nested: { Redemptions: 'InviteRedemptionEntry' },
  },
  InviteRedemptionEntry: { required: ['Member', 'RedeemedAtUnix', 'JoinState'] },

  // NOTE: no TS interface models the governance-grant family yet (the SDK has
  // no governance API — raw-fetch per the SKILL §12 item-1 carve-out for
  // endpoints with no client method); these assert the Go shape so the fixture
  // stays honest for the client that adds it.
  // GrantEntry.Access takes any AccessLevel name; CitedAttestations elements
  // are packed base32 Address strings (opaque — not nested wire objects).
  GrantEntry: {
    required: ['Access'],
    optional: ['Member'],
  },
  GovernanceGrantRequest: {
    required: ['Planet', 'Channel'],
    optional: ['Parent', 'MemberGrants', 'DefaultGrants', 'CitedAttestations'],
    nested: { MemberGrants: 'GrantEntry', DefaultGrants: 'GrantEntry' },
  },
  GovernanceGrantResponse: { required: ['PlanetID', 'Channel'] },

  // Address is BASE64 — opaque transport bytes (Go []byte), NOT a base32 UID.
  // types.ts VaultEndpoint / ResolveResponse / SearchMatch /
  // FederationPeerEntry mirror these (client.resolve/search/federationPeers).
  VaultEndpoint: { required: ['Transport', 'Address'] },
  ResolveRequest: { required: ['FQDN'] },
  ResolveResponse: {
    required: ['FQDN', 'PlanetID', 'AnsweredBy', 'TrustState',
      'PinPrecedence', 'Ambiguous', 'Hops'],
    optional: ['VaultAddrs'],
    nested: { VaultAddrs: 'VaultEndpoint' },
  },
  SearchRequest: { required: ['Query'], optional: ['Limit'] },
  SearchResponse: {
    required: ['Matches'],
    nested: { Matches: 'SearchMatch' },
  },
  SearchMatch: {
    required: ['PlanetID', 'FQDN', 'AnsweredBy', 'Score', 'AppName', 'AppDesc'],
    optional: ['Platforms'],
  },
  FederationPeersResponse: {
    required: ['Peers'],
    nested: { Peers: 'FederationPeerEntry' },
  },
  FederationPeerEntry: {
    required: ['FederationID'],
    optional: ['VaultAddrs', 'Label'],
    nested: { VaultAddrs: 'VaultEndpoint' },
  },

  // Cell is a packed base32 amp.Address (types.ts Address): the BlobRef cell
  // a sealed blob resolves by on a node that did not seal it.
  MediaResolveRequest: {
    required: ['Blob'],
    optional: ['PlanetTag', 'Cell'],
    nested: { Blob: 'Tag' },
  },
  // amp.Tag JSON (Go tagJSON): every field omitempty.
  // The wire key is ContentTypeRaw (types.ts BlobRef matches).
  Tag: {
    required: [],
    optional: ['UID', 'I', 'J', 'K', 'Units', 'ContentTypeRaw', 'URI', 'Text'],
  },
  // The upload door's answer: the Tag's keys plus Cell, the BlobRef cell the
  // upload wrote (absent only from a fixture backend) — types.ts BlobRef.Cell.
  UploadResponse: {
    required: [],
    optional: ['UID', 'I', 'J', 'K', 'Units', 'ContentTypeRaw', 'URI', 'Text', 'Cell'],
  },
  // GET /api/v1/uploads/node: the member's uploads node on the planet, which
  // only the node derives.
  UploadsNodeResponse: {
    required: ['PlanetID', 'MemberID', 'Node'],
    optional: [],
  },

  // Operator tier — Go-only by ruling (see OPERATOR_GO_ONLY below): these
  // assert the Go wire shape so the fixtures stay honest, and deliberately
  // have NO types.ts interface and NO client method.
  PlanetCreateRequest: {
    required: [],
    optional: ['Tag', 'Brand'],
    nested: { Tag: 'Tag', Brand: 'Brand' },
  },
  PlanetCreateResponse: {
    required: [],
    optional: ['PlanetID', 'Tag', 'Public'],
  },
  BrandSetRequest: {
    required: [],
    optional: ['Planet', 'Brand'],
    nested: { Planet: 'Tag', Brand: 'Brand' },
  },
  BrandSetResponse: {
    required: [],
    optional: ['PlanetID'],
  },
  ForumsReserveRequest: {
    required: [],
    optional: ['Address', 'MemberID'],
  },
  ForumsReserveResponse: { required: ['MemberID'] },
  // amp.Brand / amp.BrandIdentity (proto-generated; every field omitempty).
  // types.ts mirrors them read-side (client.getBrand over the items rail);
  // the operator WRITE verbs above stay Go-only.  Targets/Links/BundledCrates/
  // DefaultPlanets elements are unexercised by fixtures today.
  Brand: {
    required: [],
    optional: ['Identity', 'OrgHomeURL', 'AppHomeURL', 'Targets',
      'CrateSnapshotURL', 'Links', 'BundledCrates', 'TemplateSet', 'DefaultPlanets'],
    nested: { Identity: 'BrandIdentity', TemplateSet: 'Tag' },
  },
  BrandIdentity: {
    required: [],
    optional: ['AppName', 'OrgName', 'AppDomain', 'AppDesc', 'URLSchemes', 'NamedBy'],
    nested: { NamedBy: 'Tag' },
  },
};

// Keys carrying app-defined payloads (json.RawMessage Go-side) — any inner
// keys are legal, so they are exempt from nested checks by construction
// (absent from `nested` above): TxOp.Value, Item.Value, SubscribeFrame.Value,
// EditEntry.Body.

const FIXTURE_FILES = [
  'login.json',
  'tx-item.json',
  'subscribe.json',
  'edits.json',
  'invite.json',
  'governance.json',
  'vault.json',
  'media.json',
  'operator.json',
] as const;

const shapesChecked = new Set<string>();

function checkShape(value: unknown, shapeName: string, path: string): void {
  const spec = SHAPES[shapeName];
  expect(spec, `${path}: unknown shape ${shapeName} — add it to SHAPES`).toBeDefined();
  shapesChecked.add(shapeName);

  expect(value, `${path}: expected a wire object`).toBeTypeOf('object');
  expect(value, `${path}: expected a wire object, got null`).not.toBeNull();
  const obj = value as Record<string, unknown>;

  const known = new Set([...spec.required, ...(spec.optional ?? [])]);
  for (const key of spec.required) {
    expect(
      Object.prototype.hasOwnProperty.call(obj, key),
      `${path}: required key ${shapeName}.${key} missing from fixture`,
    ).toBe(true);
  }
  for (const key of Object.keys(obj)) {
    expect(
      known.has(key),
      `${path}: fixture key ${shapeName}.${key} is not in the ${shapeName} shape table — wire drift or stale table`,
    ).toBe(true);
  }

  for (const [key, subShape] of Object.entries(spec.nested ?? {})) {
    const sub = obj[key];
    if (sub === undefined || sub === null) continue;
    if (Array.isArray(sub)) {
      sub.forEach((el, i) => checkShape(el, subShape, `${path}.${key}[${i}]`));
    } else {
      checkShape(sub, subShape, `${path}.${key}`);
    }
  }
}

// ── Structural fixture checks ────────────────────────────────────────

describe('wire fixtures match the Go shapes', () => {
  for (const file of FIXTURE_FILES) {
    it(file, () => {
      const entries = loadFixture(file);
      expect(Object.keys(entries).length).toBeGreaterThan(0);
      for (const [name, value] of Object.entries(entries)) {
        const shape = name.split('.')[0];
        checkShape(value, shape, `${file}#${name}`);
      }
    });
  }

  it('every shape table is exercised by a fixture', () => {
    for (const shape of Object.keys(SHAPES)) {
      expect(shapesChecked.has(shape), `shape ${shape} never checked — fixture entry deleted?`).toBe(true);
    }
  });
});

// ── OPERATOR_GO_ONLY — the node-operator tier has NO browser binding ─
//
// testdata/operator-go-only.json lists the /api/v1/admin/* verbs: the
// node-operator Bearer is higher-privilege than a member session and must
// never normalize into XSS-exposed browser JS.  The Go side pins the same
// manifest's shapes into its drift guard; this side asserts the INVERSE — no
// AmpWebClient method for any verb, and no admin endpoint string in client
// source.  A verb ruled NodeAdminModule=true binds ONLY in src/admin.ts
// (AmpAdminClient — Node-only subpath export, never exported from the
// browser entry); its endpoint string is confined to that module.  Adding or
// relaxing a binding therefore fails here until the manifest itself is
// edited (a reviewed act).

interface OperatorVerb {
  Verb: string;
  Endpoint: string;
  Request: string;
  Response: string;
  NodeAdminModule?: boolean;
}

const OPERATOR_GO_ONLY = (loadFixture('operator-go-only.json') as unknown as {
  Verbs: OperatorVerb[];
}).Verbs;

/** Every non-test source file under src/ (the shipped client surface). */
function clientSourceFiles(): string[] {
  const srcDir = dirname(fileURLToPath(import.meta.url));
  return readdirSync(srcDir, { recursive: true, encoding: 'utf8' })
    .filter(f => /\.(ts|tsx)$/.test(f) && !/\.test\.ts$/.test(f) && !f.endsWith('.d.ts'))
    .map(f => join(srcDir, f));
}

describe('OPERATOR_GO_ONLY manifest — no browser binding', () => {
  it('manifest lists the node-operator tier', () => {
    expect(OPERATOR_GO_ONLY.length).toBeGreaterThan(0);
  });

  it('every operator shape is drift-guarded (present in SHAPES)', () => {
    for (const verb of OPERATOR_GO_ONLY) {
      for (const shape of [verb.Request, verb.Response]) {
        expect(SHAPES[shape], `operator shape ${shape} missing from SHAPES`).toBeDefined();
      }
    }
  });

  it('AmpWebClient exposes no method for an operator verb', () => {
    const methods = new Set(Object.getOwnPropertyNames(AmpWebClient.prototype));
    for (const verb of OPERATOR_GO_ONLY) {
      expect(
        methods.has(verb.Verb),
        `AmpWebClient.${verb.Verb}() exists — operator verbs never bind in the browser client; edit operator-go-only.json only via review`,
      ).toBe(false);
    }
  });

  it('admin endpoint strings appear only where the manifest rules them', () => {
    const srcDir = dirname(fileURLToPath(import.meta.url));
    for (const file of clientSourceFiles()) {
      const isAdminModule = relative(srcDir, file) === 'admin.ts';
      // Strip comments — an endpoint may be DOCUMENTED (e.g. the shared
      // EmailCredential shape lists its four endpoints), never called.
      const code = readFileSync(file, 'utf8')
        .replace(/\/\*[\s\S]*?\*\//g, '')
        .replace(/^\s*\/\/.*$/gm, '');
      for (const verb of OPERATOR_GO_ONLY) {
        if (verb.NodeAdminModule && isAdminModule) continue;   // the one ruled home
        expect(
          code.includes(verb.Endpoint),
          `${relative(srcDir, file)} references ${verb.Endpoint} — operator verbs bind only per the manifest`,
        ).toBe(false);
      }
    }
  });

  it('the browser entry (index.ts) does not export the admin module', () => {
    const srcDir = dirname(fileURLToPath(import.meta.url));
    const entry = readFileSync(join(srcDir, 'index.ts'), 'utf8')
      .replace(/\/\*[\s\S]*?\*\//g, '')
      .replace(/^\s*\/\/.*$/gm, '');
    expect(
      /from\s+['"]\.\/admin(\.js)?['"]/.test(entry) || /import\s+['"]\.\/admin(\.js)?['"]/.test(entry),
      'index.ts exports ./admin — the node-operator tier must stay out of the browser surface',
    ).toBe(false);
  });

  it('every NodeAdminModule verb binds in AmpAdminClient (and only those verbs)', () => {
    const methods = new Set(Object.getOwnPropertyNames(AmpAdminClient.prototype));
    for (const verb of OPERATOR_GO_ONLY) {
      expect(
        methods.has(verb.Verb),
        verb.NodeAdminModule
          ? `AmpAdminClient.${verb.Verb}() missing — the manifest rules it into the admin module`
          : `AmpAdminClient.${verb.Verb}() exists — the manifest does not rule this verb into the admin module`,
      ).toBe(verb.NodeAdminModule === true);
    }
  });
});

// ── Enum-name goldens ────────────────────────────────────────────────

// `satisfies` ties each hand-list to the TS union at typecheck time; the
// runtime toEqual ties it to the shared fixture the Go side verifies.
const ACCESS_LEVELS = [
  'NotAllowed', 'Invite', 'Private',
  'ReadOnly', 'Watchdog', 'ReadWrite', 'Moderator', 'Admin',
] as const satisfies readonly AccessLevel[];

const WITHDRAW_REASONS = [
  'Consent', 'Inaccuracy', 'Outdated', 'Coerced',
  'Forgotten', 'Departed', 'InviteRecall', 'Retracted',
] as const satisfies readonly WithdrawReason[];

const INVITE_STATUSES = [
  'InviteActive', 'InviteRevoked', 'InvitePaused',
] as const satisfies readonly InvitePolicyEntry['Status'][];

const TRUST_STATES = [
  'Unchecked', 'Verified', 'Refuted',
] as const satisfies readonly TrustState[];

describe('enum-name goldens', () => {
  const golden = loadFixture('access.json') as {
    AccessLevels: string[];
    WithdrawReasons: string[];
    InviteStatuses: string[];
    TrustStates: string[];
  };

  it('AccessLevel union matches the golden', () => {
    expect(golden.AccessLevels).toEqual([...ACCESS_LEVELS]);
  });

  it('WithdrawReason union matches the golden', () => {
    expect(golden.WithdrawReasons).toEqual([...WITHDRAW_REASONS]);
  });

  it('InvitePolicyEntry.Status union matches the golden', () => {
    expect(golden.InviteStatuses).toEqual([...INVITE_STATUSES]);
  });

  it('TrustState union matches the golden', () => {
    expect(golden.TrustStates).toEqual([...TRUST_STATES]);
  });
});

// ── CryptoKitID golden ───────────────────────────────────────────────

describe('CryptoKitID table matches the golden', () => {
  const golden = loadFixture('cryptokits.json') as {
    Kits: { Name: string; TsKitID: number; GoUID: string }[];
  };

  it('every golden kit maps to the TS small-int', () => {
    const table = CryptoKitID as Record<string, number>;
    for (const kit of golden.Kits) {
      expect(table[kit.Name], `kit ${kit.Name} missing from CryptoKitID`).toBe(kit.TsKitID);
    }
  });

  it('every TS kit appears in the golden', () => {
    const goldenNames = new Set(golden.Kits.map(kit => kit.Name));
    for (const name of Object.keys(CryptoKitID)) {
      expect(goldenNames.has(name), `CryptoKitID.${name} missing from the golden`).toBe(true);
    }
  });

  it('Go kit UIDs equal the forge-generated safe consts (identity, not just form)', () => {
    for (const kit of golden.Kits) {
      if (kit.Name === 'Unspecified') {
        expect(kit.GoUID).toBe('');
        continue;
      }
      const generated = (Crypto as Record<string, { id: UID }>)[kit.Name];
      expect(generated, `kit ${kit.Name} missing from generated safe consts`).toBeDefined();
      expect(uidBase32(generated.id)).toBe(kit.GoUID);
    }
  });
});

// ── Forge-generated consts — canary UIDs ─────────────────────────────
//
// src/generated/*.ts compiles from the same .consts.sdl sources as the Go and
// C# consts, so identity holds by construction; these canaries pin a handful
// of UIDs AS BYTES so a regen against edited sources (or a broken emitter)
// fails here instead of shipping.  Values verified against
// amp/std/amp.std.consts.go.

const STD_CANARIES: Record<string, { id: UID; text: string }> = {
  App: {
    id: [0x9FC2012FD63F847An, 0x51AA55A31D90CD25n],
    text: 'app',
  },
  ChannelTypeSpreadsheet: {
    id: [0x1C0062A36805F2FBn, 0xC37F9A8B51C0A909n],
    text: 'channel.type.Spreadsheet',
  },
  LawMemberKind_Person: {
    id: [0x9066A58EE8084472n, 0x7ECCB4DC966DA647n],
    text: 'amp.law.MemberKind.Person',
  },
  LawAttestationModality_Asserted: {
    id: [0x75C91DBFE351CFA4n, 0xBDF0BBC9911BA504n],
    text: 'amp.law.AttestationModality.Asserted',
  },
  LawEquivalenceStrength_Identity: {
    id: [0x7A180A04688254AFn, 0xEDCDADDC2F98FC54n],
    text: 'amp.law.EquivalenceStrength.Identity',
  },
};

describe('generated std consts carry the Go-side UIDs', () => {
  it('canary tag entries match byte-for-byte', () => {
    for (const [name, want] of Object.entries(STD_CANARIES)) {
      const got = (Attr as Record<string, { id: UID; text: string }>)[name];
      expect(got, `Attr.${name} missing from generated consts`).toBeDefined();
      expect(got.id).toEqual(want.id);
      expect(got.text).toBe(want.text);
    }
  });

  it('Session.ContextID matches the SDL literal', () => {
    expect(Session.ContextID).toEqual([0x0n, 0x777n]);
  });
});

// uidBase32 renders a UID in canonic base32 — 26 lowercase geohash digits
// grouped 5-5-6-5-5 by '-' — the stdlib/tag `UID.Base32()` port (test-local:
// the SDK itself never renders UIDs; the server does).
const BASE32_ALPHABET = '0123456789bcdefghjkmnpqrstuvwxyz';
const BASE32_DASH_SLOTS = new Set([5, 11, 18, 24]); // '-' slots of 5-5-6-5-5

function uidBase32(uid: UID): string {
  let hi = uid[0];
  let lo = uid[1];
  const out = new Array<string>(30);
  let isZero = true;
  for (let i = 29; i >= 0; i--) {
    if (BASE32_DASH_SLOTS.has(i)) {
      out[i] = '-';
      continue;
    }
    const digit = Number(lo & 0x1Fn);
    if (digit !== 0) isZero = false;
    out[i] = BASE32_ALPHABET[digit];
    lo = ((hi & 0x1Fn) << 59n) | (lo >> 5n);
    hi >>= 5n;
  }
  return isZero ? '0' : out.join('');
}
