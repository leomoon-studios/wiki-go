# OpenID Connect login (Authelia, Keycloak, Authentik, …)

Wiki-Go can act as an OpenID Connect (OIDC) client. Users click **Sign in with
SSO** on the login page, authenticate at the provider (Authelia, Keycloak,
Authentik, …) and come back with a normal Wiki-Go session. Local users from
`config.yaml` keep working, so you always have a break-glass admin account.

* Authorization code flow with PKCE (S256), `state` and `nonce`
* ID token signature, issuer, audience, expiry and nonce are verified
  (RS*/PS*/ES* keys from the provider's JWKS; `none` and HMAC are refused)
* Groups from the provider are mapped to Wiki-Go roles and also become the
  user's groups, so `access_rules` that use groups work with SSO users
* No new dependency: the client uses only the Go standard library

## 1. Authelia (`configuration.yml`, 4.38+)

```yaml
identity_providers:
  oidc:
    # hmac_secret and jwks are required once at the provider level
    clients:
      - client_id: wikigo
        client_name: Wiki-Go
        # authelia crypto hash generate pbkdf2 --variant sha512 --random --random.length 72
        client_secret: '$pbkdf2-sha512$310000$...'
        public: false
        authorization_policy: two_factor        # or one_factor
        require_pkce: true
        pkce_challenge_method: S256
        redirect_uris:
          - https://wiki.example.com/api/oidc/callback
        scopes: [openid, profile, email, groups]
        token_endpoint_auth_method: client_secret_basic
```

The group names the wiki sees are the groups of the user in Authelia's user
database. Since Authelia 4.39 claims such as `groups` and `preferred_username`
are only released at the *userinfo* endpoint by default; Wiki-Go reads both the
ID token and userinfo, so no `claims_policy` is needed.

## 2. Wiki-Go (`data/config.yaml`)

```yaml
server:
    public_url: "https://wiki.example.com"
oidc:
    enabled: true
    issuer: "https://auth.example.com"
    client_id: "wikigo"
    client_secret: ""            # prefer the environment variable below
    scopes: ["openid", "profile", "email", "groups"]
    username_claim: "preferred_username"
    groups_claim: "groups"
    group_roles:
        "wiki-admins": "admin"
        "wiki-editors": "editor"
    default_role: "viewer"       # "" = refuse users matching no group
    link_local_users: false
```

Provide the secret through the environment instead of the file:

```yaml
environment:
  WIKIGO_OIDC_CLIENT_SECRET: "the-plain-text-secret"
```

| Option | Meaning |
| --- | --- |
| `redirect_url` | Override the callback URL. Default: `public_url` + `/api/oidc/callback` (the base path is included automatically). |
| `group_roles` | Provider group → `admin`, `editor` or `viewer`. If several match, the highest role wins. Unknown role names are ignored. |
| `default_role` | Role for users who match no group. Empty means they are refused. |
| `logout` | Also end the provider session when a user logs out of the wiki (see "Simultaneous logout"). Off by default. |
| `logout_url` | Where to send the browser on logout instead of the provider's `end_session_endpoint`. |
| `link_local_users` | By default an SSO user whose name equals a local user is refused, so an SSO identity can never be confused with a local account. |

Roles are re-evaluated at every SSO login. Changing a user's groups at the
provider takes effect at their next login (existing sessions last up to 24 h).

## 3. Traefik + Docker Compose

```yaml
services:
  wiki-go:
    image: leomoonstudios/wiki-go
    volumes: ["./data:/wiki/data"]
    environment:
      WIKIGO_OIDC_CLIENT_SECRET: ${WIKIGO_OIDC_CLIENT_SECRET}
    networks: [proxy]
    labels:
      - traefik.enable=true
      - traefik.http.routers.wiki.rule=Host(`wiki.example.com`)
      - traefik.http.routers.wiki.entrypoints=websecure
      - traefik.http.routers.wiki.tls.certresolver=letsencrypt
      - traefik.http.services.wiki.loadbalancer.server.port=8080
      # Do NOT put Authelia's forward-auth middleware on this router: the
      # wiki authenticates users itself through OIDC.
networks:
  proxy:
    external: true
```

Set `server.trusted_proxies` to Traefik's address/CIDR if you want the real
client IP in logs and for login banning. The wiki container must be able to
reach `https://auth.example.com` (Authelia's public URL) from inside the
Docker network, because it contacts the provider server-to-server for
discovery, keys, token and userinfo. If your DNS does not resolve it there,
add an `extra_hosts` entry or a network alias on Traefik.

## 4. Simultaneous logout (optional)

By default, logging out of Wiki-Go ends the wiki session only; the provider
session stays active, so *Sign in with SSO* signs the user straight back in.
With `logout: true`, the wiki logout also sends the browser to the provider:

* **Providers with RP-initiated logout** (Keycloak, Authentik, …): Wiki-Go uses
  the `end_session_endpoint` from discovery and sends `id_token_hint`,
  `client_id` and `post_logout_redirect_uri` (`<public_url>/login`). Register that
  URI as a post-logout redirect URI at the provider. The ID token is kept in the
  session only for this purpose.
* **Authelia**: when this was written, Authelia published no
  `end_session_endpoint` (it has its own `/logout?rd=` page). Set `logout_url`:

  ```yaml
  oidc:
      logout: true
      logout_url: "https://auth.example.com/logout?rd=https://wiki.example.com/login"
  ```

  Authelia only redirects to addresses under its protected cookie domain. If
  Authelia later publishes `end_session_endpoint`, remove `logout_url` and the
  standard mechanism is used.

If `logout: true` but no endpoint is available, the wiki logs a warning and
performs the local logout only.

## 5. Behaviour and limits

* There is no option yet to hide the password form (SSO-only mode).
* Provider-initiated (back-channel/front-channel) logout is not implemented.

## Troubleshooting

Failures redirect to the login page with a generic message; the reason is in
the Wiki-Go log (`[WARN] OIDC: …`):

| Log message | Likely cause |
| --- | --- |
| `oidc discovery: …` | The wiki cannot reach `issuer`, or `issuer` differs from the provider's (watch trailing slashes and `http`/`https`). |
| `code exchange failed: token endpoint: status 401` | Wrong client secret, or the client uses another `token_endpoint_auth_method`. |
| `code exchange failed: … status 400` | `redirect_url` differs from the URI registered at the provider, or PKCE is misconfigured. |
| `id_token rejected: … audience` | `client_id` mismatch. |
| `no group maps to a role and default_role is empty` | Add the group to `group_roles` or set `default_role`. |
| `name collides with a local user` | See `link_local_users`. |
| `callback with missing or mismatched state` | Cookies blocked, or `allow_insecure_cookies` is needed on plain HTTP. |
| `OIDC logout is enabled but the provider has no end_session_endpoint` | Set `oidc.logout_url`. |

## Session lifetime and disabling OIDC

While OIDC is enabled, provider group changes still take effect at the next OIDC login; an existing wiki session can last up to 24 hours. Provider-initiated logout remains unsupported. Disabling OIDC revokes only sessions created by OIDC, including persisted sessions restored after restart. Local password sessions and trusted-header SSO sessions remain valid, even when they share a username with an OIDC identity.

An incomplete configuration is also inactive: removing the issuer, client ID, or effective client secret, including `WIKIGO_OIDC_CLIENT_SECRET` when no file secret remains, revokes OIDC sessions. Cleanup runs at handler initialization and on requests while inactive. Presented OIDC cookies are expired and removed before authorization. If revocation cannot be written to the session store, requests presenting an OIDC session receive 503 until persistence recovers; unrelated sessions remain usable. Pending OIDC logins observed during disablement are discarded, so re-enabling requires a fresh login.

## Login admission and retries

OIDC login starts use a separate per-client token bucket: a burst of ten starts, refilling one start every ten seconds. Each client can have at most ten pending flows. Client IPs follow the existing trusted-proxy rules; arbitrary forwarding headers from untrusted peers cannot bypass the limit. Clients sharing a NAT address share this budget. Rejected starts return 429 with `Retry-After`, without issuing a new state cookie or redirecting to the provider. Password-login failure banning is unchanged.

The pending-flow store retains at most 2,000 entries for up to ten minutes. Starting another flow with an existing state cookie replaces that browser's previous pending flow. At global capacity, an admitted start evicts the oldest pending flow. A user returning from an evicted flow sees the normal SSO failure and must retry. This permits recovery after a finite fill without silently issuing an untracked flow, but does not guarantee availability during sustained distributed overload. Limiter bookkeeping is also bounded; if all client slots are active, a new client must retry after capacity becomes available. Pending flows are in memory and are lost on process restart; deployment across multiple application processes requires routing a flow back to the process that started it.

## Return destinations under a base path

The login page accepts a public same-site return URI, such as `/wiki/guide?x=1` when `server.base_path` is `/wiki`. Internally generated login links mark already wiki-relative targets with `redirect_scope=wiki`, preserving local password login and documents whose names repeat a mount segment. The rendered SSO link and direct `/api/oidc/login?redirect=...` calls use wiki-relative destinations: `redirect=/guide?x=1` returns to `/wiki/guide?x=1`, while `redirect=/wiki/guide` intentionally returns to the distinct document `/wiki/wiki/guide`.

The callback adds the configured base path once. Queries, safe escaped document names, and explicitly supplied fragments are preserved. Outside-mount public return URIs, external destinations, control characters, backslashes, and dot-segment paths fall back to the wiki root. Keep callback and post-logout redirect URIs registered with the provider consistent with `public_url` and `base_path`.
