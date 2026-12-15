# Trusted-Proxy Single Sign-On

[Single Sign-On overview](/1-get-started/03-configuration/single-sign-on)

Trusted-proxy SSO lets an authentication gateway sign users in before forwarding requests to Wiki-Go. For example, Traefik can authenticate through Authelia and supply `Remote-User` and `Remote-Groups`. Wiki-Go creates a normal session from that identity and applies its roles and document access rules.

## Prepare the proxy boundary

The application accepts identity headers only when the direct connection comes from `server.trusted_proxies`. Restrict the wiki's backend port to the authenticating proxy and configure that proxy to replace client-supplied identity headers with verified values. Use the proxy's exact address where possible; a trusted network range also trusts every host in that range.

In Docker Compose, keep the wiki on the proxy's private network and omit host `ports` mappings. Publish the HTTPS entry point through the proxy. Configure your provider's access policy to authenticate wiki requests and release the username and comma-separated groups.

## Configure Wiki-Go

Merge these sections into `data/config.yaml`, retaining your existing users and access rules. Replace the trusted proxy address with the address Wiki-Go actually sees:

```yaml
server:
    public_url: "https://wiki.example.com"
    base_path: ""
    allow_insecure_cookies: false
    trusted_proxies: ["172.18.0.5"]
oidc:
    enabled: false
sso:
    enabled: true
    user_header: "Remote-User"
    groups_header: "Remote-Groups"
    group_roles:
        "wiki-admins": "admin"
        "wiki-editors": "editor"
        "wiki-users": "viewer"
    default_role: ""
    link_local_users: false
    logout_url: ""
```

Both header names are configurable. `Remote-Groups` is parsed as comma-separated group names. Group-role mappings and the resulting access-rule groups use exact group names. The highest matching role wins; this example refuses identities with no mapped group. Set `default_role: "viewer"` if other authenticated identities should be admitted as viewers.

Restart Wiki-Go after editing the configuration. A changed Docker proxy address must also be reflected in `trusted_proxies`; use stable addressing or a deliberately isolated proxy network when needed.

## Example: Traefik with Authelia

The following Traefik file-provider excerpt assumes Authelia is reachable as `authelia:9091`, Wiki-Go as `wiki-go:8080`, and the `websecure` entry point already has HTTPS configured. It defines the wiki router, backend, and forward-auth middleware; provider storage, user database, and access policy are configured separately.

```yaml
http:
    routers:
        wiki:
            rule: "Host(`wiki.example.com`)"
            entryPoints: ["websecure"]
            tls: {}
            middlewares: ["wiki-auth"]
            service: "wiki"
    services:
        wiki:
            loadBalancer:
                servers:
                    - url: "http://wiki-go:8080"
    middlewares:
        wiki-auth:
            forwardAuth:
                address: "http://authelia:9091/api/authz/forward-auth"
                authResponseHeaders:
                    - "Remote-User"
                    - "Remote-Groups"
```

Traefik's `authResponseHeaders` copies the selected authentication response headers to the backend request, replacing conflicting values. See the [Traefik ForwardAuth reference](https://doc.traefik.io/traefik/reference/routing-configuration/http/middlewares/forwardauth/) and [Authelia Traefik integration guide](https://www.authelia.com/integration/proxies/traefik/) for the proxy/provider settings appropriate to your deployment.

For a wiki served under `/wiki`, set `server.public_url` to the origin, set `server.base_path: "/wiki"`, and configure the proxy router to match that prefix. Forward the prefix unchanged; do not strip it. The example above serves the entire host.

## Verify sign-in and local recovery

1. Open the wiki through the HTTPS proxy and complete the provider login.
2. Verify an authenticated viewer, editor, and admin receive their intended wiki roles and document access.
3. Verify a request outside the trusted proxy cannot create an identity by supplying `Remote-User` or `Remote-Groups`.
4. Verify the local `/login` page still accepts the local admin's password, or `/wiki/login` under the example base path. The proxy's policy must allow the recovery access you intend to use.

A valid local password session takes precedence over header sign-in. An existing OIDC session also takes precedence while OIDC is active. Role and group changes take effect when a trusted request supplies the updated identity headers. A different proxy identity on the same browser creates a new header-SSO session.

Requests carrying no identity headers do not create a new header-SSO identity. If they carry a previously issued wiki session, that session can remain valid until it expires; consider this when configuring paths that bypass forward authentication.

## Logout and disabling header SSO

With only wiki logout, the proxy may authenticate the next request immediately and sign the user back in. Set `sso.logout_url` to your provider's documented browser-logout URL if wiki logout should also end that provider session. Include a return destination accepted by the provider, with the wiki base path if applicable. The field is optional, but Wiki-Go logs a warning when header SSO is enabled without it.

Setting `sso.enabled: false` or emptying `sso.user_header`, then restarting, prevents new header sign-ins. Stored header-SSO sessions are revoked on the next request, including restored sessions. Local and OIDC sessions remain valid. Requests presenting a header-SSO session fail closed if revocation cannot be saved.

## Troubleshooting

| Symptom | Check |
| --- | --- |
| Identity header ignored | `trusted_proxies` contains the direct proxy address, not an address supplied in a forwarding header. |
| No header identity appears | The proxy forwards the configured response headers and the request passes through authentication. |
| Authenticated user receives 403 | At least one group maps to a role, or an appropriate `default_role` is configured. |
| External name matches a local account | Use distinct usernames, or deliberately enable `link_local_users`. |
| Wiki logout immediately signs in again | Configure provider logout through `sso.logout_url`. |
| Revocation fails after disabling SSO | The wiki can write its session store. |
