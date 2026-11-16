import type { Page, Route } from '@playwright/test';
import { randomBytes, randomUUID } from 'node:crypto';

// Stateful stand-in for the Go API. It does not verify WebAuthn signatures —
// the Go side has its own tests for that — it only stores what the browser
// sends and plays it back, which is exactly what the client-side crypto
// (PRF → wrap key → master KEK → per-request keys) needs to work for real.

const b64url = (b: Buffer) => b.toString('base64url');

export interface FakeRequest {
  id: string;
  token: string;
  description: string;
  created_at: string;
  expires_at: string;
  submitted_at: string | null;
  retrieved_at: string | null;
  status: 'pending' | 'submitted' | 'retrieved' | 'expired';
  form_schema: { id: string; label: string; type: string; placeholder?: string }[];
  wrapped_key_b64: string;
  wrap_iv_b64: string;
  ciphertext_b64?: string;
  iv_b64?: string;
}

export interface FakeOptions {
  signup?: { available: boolean; bootstrap?: boolean; invite_required?: boolean };
  inviteToken?: string;
}

export class FakeApi {
  username = 'alice';
  prfSaltB64 = b64url(randomBytes(32));
  userIdB64 = b64url(randomBytes(16));
  loggedIn = false;
  credential: { id: string; rawId: string; wrapped: string; iv: string } | null = null;
  credentials: { id: string; label: string; transports: string[]; created_at: string; last_used_at: string | null }[] = [];
  requests = new Map<string, FakeRequest>();
  audit: { id: number; occurred_at: string; actor: string; action: string; request_id: string | null; ip: string | null; user_agent: string | null }[] = [];
  signupBodies: Record<string, unknown>[] = [];

  constructor(private opts: FakeOptions = {}) {}

  seedRequest(partial: Partial<FakeRequest> = {}): FakeRequest {
    const now = Date.now();
    const r: FakeRequest = {
      id: randomUUID(),
      token: b64url(randomBytes(16)),
      description: 'WLAN-Passwort Büro',
      created_at: new Date(now - 3600_000).toISOString(),
      expires_at: new Date(now + 72 * 3600_000).toISOString(),
      submitted_at: null,
      retrieved_at: null,
      status: 'pending',
      form_schema: [{ id: 'secret', label: 'Geheimnis', type: 'textarea' }],
      wrapped_key_b64: b64url(randomBytes(48)),
      wrap_iv_b64: b64url(randomBytes(12)),
      ...partial
    };
    this.requests.set(r.id, r);
    return r;
  }

  private log(action: string, request_id: string | null = null) {
    this.audit.unshift({
      id: this.audit.length + 1,
      occurred_at: new Date().toISOString(),
      actor: 'operator:' + this.username,
      action,
      request_id,
      ip: '203.0.113.42',
      user_agent: 'Mozilla/5.0 (iPhone; CPU iPhone OS 17_0 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.0 Mobile/15E148 Safari/604.1'
    });
  }

  private summary(r: FakeRequest) {
    const { wrapped_key_b64: _a, wrap_iv_b64: _b, ciphertext_b64: _c, iv_b64: _d, ...rest } = r;
    return { ...rest, view_count: 2 };
  }

  async install(page: Page) {
    await page.route('**/api/**', (route) => this.handle(route));
  }

  private json(route: Route, status: number, body?: unknown) {
    return route.fulfill({
      status,
      contentType: 'application/json',
      body: body === undefined ? '' : JSON.stringify(body)
    });
  }

  private err(route: Route, status: number, error: string, message = error) {
    return this.json(route, status, { error, message });
  }

  private async handle(route: Route) {
    const req = route.request();
    const url = new URL(req.url());
    const p = url.pathname;
    const m = req.method();
    const body = () => (req.postData() ? JSON.parse(req.postData()!) : {});
    let mm: RegExpMatchArray | null;

    // --- auth ---
    if (m === 'GET' && p === '/api/admin/auth/signup/status') {
      return this.json(route, 200, this.opts.signup ?? { available: true, bootstrap: true, invite_required: false });
    }
    if (m === 'POST' && p === '/api/admin/auth/signup/begin') {
      const b = body();
      this.signupBodies.push(b);
      if (this.opts.inviteToken && b.invite_token !== this.opts.inviteToken) {
        return this.err(route, 403, 'invite_required');
      }
      this.username = b.username;
      return this.json(route, 200, {
        options: {
          publicKey: {
            rp: { name: 'GoGrab', id: 'localhost' },
            user: { id: this.userIdB64, name: b.username, displayName: b.username },
            challenge: b64url(randomBytes(32)),
            pubKeyCredParams: [
              { type: 'public-key', alg: -7 },
              { type: 'public-key', alg: -257 }
            ],
            timeout: 60000,
            authenticatorSelection: { residentKey: 'preferred', userVerification: 'preferred' },
            attestation: 'none'
          }
        },
        session_token: 'signup-token',
        prf_salt_b64: this.prfSaltB64
      });
    }
    if (m === 'POST' && (p === '/api/admin/auth/signup/finish' || p === '/api/admin/auth/register/finish')) {
      const b = body();
      const cr = b.credential_response as { id: string; rawId: string };
      const summary = {
        id: randomUUID(),
        label: b.label || 'Primary',
        transports: ['internal'],
        created_at: new Date().toISOString(),
        last_used_at: null
      };
      if (!this.credential) {
        this.credential = { id: summary.id, rawId: cr.rawId, wrapped: b.wrapped_master_b64, iv: b.wrap_iv_b64 };
      }
      this.credentials.push(summary);
      this.loggedIn = true;
      this.log(p.includes('signup') ? 'signup.finish' : 'credential.register');
      return this.json(route, 201, summary);
    }
    if (m === 'POST' && p === '/api/admin/auth/register/begin') {
      return this.json(route, 200, {
        options: {
          publicKey: {
            rp: { name: 'GoGrab', id: 'localhost' },
            user: { id: this.userIdB64, name: this.username, displayName: this.username },
            challenge: b64url(randomBytes(32)),
            pubKeyCredParams: [{ type: 'public-key', alg: -7 }],
            excludeCredentials: this.credential ? [{ type: 'public-key', id: this.credential.rawId }] : [],
            attestation: 'none'
          }
        },
        session_token: 'register-token',
        prf_salt_b64: this.prfSaltB64
      });
    }
    if (m === 'GET' && p === '/api/admin/auth/status') {
      if (!this.loggedIn) return this.err(route, 401, 'unauthorized');
      return this.json(route, 200, {
        username: this.username,
        has_credentials: !!this.credential,
        prf_salt_b64: this.prfSaltB64
      });
    }
    if (m === 'POST' && p === '/api/admin/auth/login/begin') {
      if (!this.credential) return this.err(route, 401, 'login_failed', 'login failed');
      return this.json(route, 200, {
        options: {
          publicKey: {
            challenge: b64url(randomBytes(32)),
            rpId: 'localhost',
            allowCredentials: [{ type: 'public-key', id: this.credential.rawId }],
            userVerification: 'preferred'
          }
        },
        session_token: 'login-token',
        prf_salt_b64: this.prfSaltB64
      });
    }
    if (m === 'POST' && p === '/api/admin/auth/login/finish') {
      this.loggedIn = true;
      return this.json(route, 200, {
        credential_id_b64: this.credential!.rawId,
        wrapped_master_b64: this.credential!.wrapped,
        wrap_iv_b64: this.credential!.iv
      });
    }
    if (m === 'POST' && p === '/api/admin/auth/logout') {
      this.loggedIn = false;
      return route.fulfill({ status: 204 });
    }
    if (m === 'GET' && p === '/api/admin/auth/credentials') {
      return this.json(route, 200, this.credentials);
    }
    if (m === 'DELETE' && (mm = p.match(/^\/api\/admin\/auth\/credentials\/(.+)$/))) {
      if (this.credentials.length <= 1) return this.err(route, 409, 'last_credential');
      this.credentials = this.credentials.filter((c) => c.id !== mm![1]);
      return route.fulfill({ status: 204 });
    }

    // --- admin requests ---
    if (!this.loggedIn && p.startsWith('/api/admin/')) return this.err(route, 401, 'unauthorized');

    if (m === 'GET' && p === '/api/admin/requests') {
      const q = (url.searchParams.get('q') ?? '').toLowerCase();
      const limit = Number(url.searchParams.get('limit') ?? 20);
      const offset = Number(url.searchParams.get('offset') ?? 0);
      const all = [...this.requests.values()]
        .filter((r) => !q || r.description.toLowerCase().includes(q))
        .sort((a, b) => b.created_at.localeCompare(a.created_at));
      return this.json(route, 200, {
        items: all.slice(offset, offset + limit).map((r) => this.summary(r)),
        total: all.length,
        limit,
        offset
      });
    }
    if (m === 'POST' && p === '/api/admin/requests') {
      const b = body();
      const r = this.seedRequest({
        description: b.description,
        created_at: new Date().toISOString(),
        expires_at: new Date(Date.now() + b.expires_in_hours * 3600_000).toISOString(),
        form_schema: b.form_schema,
        wrapped_key_b64: b.wrapped_key_b64,
        wrap_iv_b64: b.wrap_iv_b64
      });
      this.log('request.create', r.id);
      return this.json(route, 201, { request_id: r.id, token: r.token });
    }
    if ((mm = p.match(/^\/api\/admin\/requests\/([^/]+)(\/retrieve)?$/))) {
      const r = this.requests.get(mm[1]!);
      if (!r) return this.err(route, 404, 'not_found');
      if (m === 'GET' && !mm[2]) return this.json(route, 200, this.summary(r));
      if (m === 'DELETE') {
        this.requests.delete(r.id);
        return route.fulfill({ status: 204 });
      }
      if (m === 'POST' && mm[2]) {
        if (r.status !== 'submitted') return this.err(route, 409, 'not_submitted');
        const out = {
          ciphertext_b64: r.ciphertext_b64,
          iv_b64: r.iv_b64,
          wrapped_key_b64: r.wrapped_key_b64,
          wrap_iv_b64: r.wrap_iv_b64
        };
        r.status = 'retrieved';
        r.retrieved_at = new Date().toISOString();
        this.log('request.retrieve', r.id);
        return this.json(route, 200, out);
      }
    }
    if (m === 'GET' && p === '/api/admin/audit') {
      return this.json(route, 200, this.audit);
    }

    // --- public ---
    if ((mm = p.match(/^\/api\/requests\/([^/]+)\/(meta|submit)$/))) {
      const r = [...this.requests.values()].find((x) => x.token === mm![1]);
      if (!r) return this.err(route, 404, 'not_found', 'Diese Anfrage existiert nicht.');
      if (mm[2] === 'meta') {
        return this.json(route, 200, {
          description: r.description,
          expires_at: r.expires_at,
          status: r.status,
          form_schema: r.form_schema,
          branding: { name: 'Acme IT <b>&</b>' }
        });
      }
      const b = body();
      r.ciphertext_b64 = b.ciphertext_b64;
      r.iv_b64 = b.iv_b64;
      r.status = 'submitted';
      r.submitted_at = new Date().toISOString();
      return this.json(route, 200, { ok: true });
    }

    return this.err(route, 404, 'fake_not_implemented', `${m} ${p}`);
  }
}
