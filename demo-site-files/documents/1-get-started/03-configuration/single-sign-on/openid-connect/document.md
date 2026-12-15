# OpenID Connect

[Single Sign-On overview](/1-get-started/03-configuration/single-sign-on)

OpenID Connect (OIDC) lets users select **Sign in with SSO**, authenticate at a provider such as Authelia, Keycloak, or Authentik, and return to Wiki-Go. Local password login remains available. Wiki-Go uses the authorization-code flow with PKCE S256 and verifies the token signature, issuer, audience, expiry, and nonce.

## Register the wiki with your provider

Create a confidential OIDC client with these settings. Replace the example host with your public wiki address.

| Provider setting | Value |
| --- | --- |
| Client ID | `wikigo` |
| Client secret | A generated secret; supply its plain-text value to Wiki-Go. |
| Flow | Authorization code |
| PKCE | Required, using S256 |
| Token endpoint authentication | `client_secret_basic` |
| Scopes | `openid`, `profile`, `email`, `groups` |
| Callback / redirect URI | `https://wiki.example.com/api/oidc/callback` |
| Post-logout redirect URI, when enabling provider logout | `https://wiki.example.com/login` |

For a wiki mounted at `https://example.com/wiki/`, register `https://example.com/wiki/api/oidc/callback` and `https://example.com/wiki/login` instead. Keep `server.public_url` as the origin, `https://example.com`, and set `server.base_path: "/wiki"`. The reverse proxy must forward the prefix unchanged.

Configure your provider to release the username and groups through the ID token or userinfo endpoint. Wiki-Go checks that userinfo belongs to the same subject as the ID token. For provider-side setup, consult the [Authelia OIDC guide](https://www.authelia.com/integration/openid-connect/introduction/) or your provider's client-registration documentation.

## Configure Wiki-Go

Merge these sections into `data/config.yaml`; retain your existing users, access rules, and other settings:

```yaml
server:
    public_url: "https://wiki.example.com"
    base_path: ""
    allow_insecure_cookies: false
sso:
    enabled: false
oidc:
    enabled: true
    issuer: "https://auth.example.com"
    client_id: "wikigo"
    client_secret: ""
    redirect_url: ""
    scopes: ["openid", "profile", "email", "groups"]
    username_claim: "preferred_username"
    groups_claim: "groups"
    group_roles:
        "wiki-admins": "admin"
        "wiki-editors": "editor"
        "wiki-users": "viewer"
    default_role: ""
    link_local_users: false
    logout: false
    logout_url: ""
```

Supply the client secret through `WIKIGO_OIDC_CLIENT_SECRET`. For Docker Compose, add this to the existing wiki service:

```yaml
environment:
    WIKIGO_OIDC_CLIENT_SECRET: "${WIKIGO_OIDC_CLIENT_SECRET:?Set the OIDC client secret}"
```

The environment value overrides `oidc.client_secret`. If the provider stores a hash of its client secret, Wiki-Go still needs the original plain-text secret, not the hash. Restart the wiki after changing the configuration or environment.

`issuer` must identify the provider whose discovery document and signing keys the wiki should use. The application must reach that provider from its own host or container. If `redirect_url` is empty, the callback URL is derived from the public origin and base path; use an override only when its value matches the URI registered at the provider.

For this setup, let OIDC handle the wiki login. Leave header SSO disabled and avoid placing a separate forward-auth login in front of the OIDC login and callback routes. Set `server.trusted_proxies` to your actual proxy addresses if you need forwarded client IPs for logs and admission limits.

## Sign in and verify permissions

1. Open `/login` on the wiki, or `/wiki/login` under the example base path, in a fresh browser session.
2. Select **Sign in with SSO**, sign in at the provider, and return to the wiki.
3. Verify a viewer can read allowed documents, an editor can edit allowed documents, and group-restricted documents remain restricted.
4. Verify your local admin can still sign in with its password. Test an external account with a different username from that local account.

The provider's groups determine the wiki role and document-access groups at login. Changes at the provider take effect on the next OIDC login; an existing wiki session can last up to 24 hours. There is no SSO-only option that hides the password form.

## Logout and disabling OIDC

By default, wiki logout ends only the wiki session. The provider's browser session stays active, so a later SSO login may succeed without another password prompt.

To request logout at a provider that publishes an `end_session_endpoint`, set `oidc.logout: true` and register the post-logout URI shown above. Wiki-Go then sends the browser to that endpoint. If your provider requires a separate logout URL, also set `oidc.logout_url` to the provider's documented logout address. A configured URL overrides the discovered endpoint. Provider-initiated front-channel and back-channel logout are not implemented.

Setting `oidc.enabled: false` and restarting revokes OIDC-created sessions, including sessions restored from disk. Incomplete OIDC settings, including loss of the effective client secret, also make OIDC inactive. Local and trusted-header SSO sessions remain valid. A session-store write failure returns 503 for a presented OIDC session until persistence recovers.

## Login retries and troubleshooting

OIDC starts allow ten requests per client in a burst, refilling one request every ten seconds, with at most ten pending logins per client. Clients sharing a NAT address share this budget. A 429 response includes `Retry-After`; wait before starting another login.

Pending logins expire after ten minutes and are lost on restart. Starting a new flow in the same browser replaces its previous pending flow. At the global limit of 2,000 pending flows, the oldest pending login may be evicted; a user returning from that flow must start again. Limiter bookkeeping is also bounded, so heavy distributed traffic can require retries. Multiple application processes need routing that returns the callback to the process that started the flow.

| Symptom | Check |
| --- | --- |
| No SSO button | OIDC is enabled and issuer, client ID, and effective secret are present. |
| Discovery or signing-key error | The wiki can reach the issuer and its certificate is trusted. |
| Token endpoint returns 401 | Client ID, secret, and `client_secret_basic` configuration agree. |
| Token endpoint returns 400 | Callback URI and PKCE settings agree with the provider. |
| No permitted group / login refused | The provider releases the configured groups claim and at least one group maps to a role, or a default role is configured. |
| Local username collision | Keep the accounts distinct, or intentionally configure `link_local_users`. |
| Missing or mismatched state | Use the same browser, accept cookies, and start a fresh flow after a restart or expired attempt. |
| 503 after disabling OIDC | The wiki can write its session store. |
