# Single sign-on through a trusted proxy (Traefik forward-auth + Authelia)

Instead of a login form, the reverse proxy authenticates users and tells
Wiki-Go who they are through request headers. With Traefik and Authelia the
headers are `Remote-User` and `Remote-Groups`. Wiki-Go turns them into a normal
session, so roles, `access_rules` and the editor all work unchanged.

Local users keep working: a session created by a password login is never
replaced by the headers, so a local admin can still sign in with a password.

> **Security.** Anyone who can reach Wiki-Go *without* going through the proxy
> could forge these headers. Wiki-Go therefore honours them only for requests
> whose source address is in `server.trusted_proxies`, but you must also make
> sure the wiki port is not published outside the proxy network.

## 1. Authelia

Protect the wiki's host with a rule, for example:

```yaml
access_control:
  rules:
    - domain: wiki.example.com
      policy: two_factor
      subject: ["group:wiki-admins", "group:wiki-editors", "group:wiki-users"]
```

## 2. Traefik + Docker Compose

```yaml
services:
  wiki-go:
    image: leomoonstudios/wiki-go
    volumes: ["./data:/wiki/data"]
    networks: [proxy]          # no "ports:" - reachable only through Traefik
    labels:
      - traefik.enable=true
      - traefik.http.routers.wiki.rule=Host(`wiki.example.com`)
      - traefik.http.routers.wiki.entrypoints=websecure
      - traefik.http.routers.wiki.tls.certresolver=letsencrypt
      - traefik.http.routers.wiki.middlewares=authelia@docker
      - traefik.http.services.wiki.loadbalancer.server.port=8080
  # Declared once, for example as labels of the authelia container:
  #   traefik.http.middlewares.authelia.forwardauth.address=http://authelia:9091/api/authz/forward-auth
  #   traefik.http.middlewares.authelia.forwardauth.trustForwardHeader=true
  #   traefik.http.middlewares.authelia.forwardauth.authResponseHeaders=Remote-User,Remote-Groups,Remote-Email,Remote-Name
networks:
  proxy:
    external: true
```

## 3. Wiki-Go (`data/config.yaml`)

```yaml
server:
    public_url: "https://wiki.example.com"
    # Traefik's address or the CIDR of the Docker network it shares with the wiki
    trusted_proxies: ["172.18.0.0/16"]
sso:
    enabled: true
    user_header: "Remote-User"
    groups_header: "Remote-Groups"
    group_roles:
        "wiki-admins": "admin"
        "wiki-editors": "editor"
    default_role: "viewer"       # "" = refuse users matching no group
    link_local_users: false
    logout_url: "https://auth.example.com/logout?rd=https://wiki.example.com/"
```

| Option | Meaning |
| --- | --- |
| `user_header` / `groups_header` | Header names. `Remote-Groups` is a comma-separated list. |
| `group_roles` | Group → `admin`, `editor` or `viewer`. If several match, the highest role wins. Unknown role names are ignored. |
| `default_role` | Role for users matching no group. Empty means they get a 403. |
| `link_local_users` | By default an identity whose name equals a local user is refused, so it can never be confused with a local account. |
| `logout_url` | See below. |

Roles are checked on every request: if a user's groups change in Authelia, the
wiki role follows immediately, and a different user on the same browser gets a
new session.

The local `/login` page and `/api/login` password endpoint remain reachable even when the proxy identity collides with a local username or has no allowed role. Under a configured base path, these endpoints use that prefix (for example `/wiki/login`). Password login always verifies the local account's credentials and takes its role and groups from the local configuration; proxy headers cannot authenticate through these endpoints. Other routes still apply the SSO role and name-collision checks, and the trusted-proxy and network-isolation requirements remain in force.

Disabling header SSO (`sso.enabled: false` or an empty `sso.user_header`) revokes stored header-SSO sessions on the next request, including sessions restored after a restart. A presented SSO cookie is expired and cannot authorize that request. If revocation cannot be saved, requests presenting an SSO session fail closed until the store is writable. Local password sessions and sessions from other identity sources remain valid.

## 4. Simultaneous logout

The proxy keeps authenticating the user as long as the Authelia session lives.
Without help, logging out of the wiki would sign the user right back in. Set
`sso.logout_url` and the wiki logout also sends the browser to Authelia's logout
page, which ends its session and returns to the `rd` address (which must be
under Authelia's protected cookie domain):

```yaml
sso:
    logout_url: "https://auth.example.com/logout?rd=https://wiki.example.com/"
```

The wiki logs a warning at startup if SSO is enabled without `logout_url`.

## Limits

* Paths that Traefik serves without forward-auth (a `bypass` policy) carry no
  headers; a wiki session created earlier stays valid there until it expires.
* On the very first page load, the browser's parallel requests may each create
  a session; only the last cookie is kept and the others expire unused.
* If the wiki is not reachable only through the proxy, do not enable this mode.

## Troubleshooting

| Log message | Likely cause |
| --- | --- |
| `SSO is enabled but server.trusted_proxies is empty` | Add Traefik's address or network CIDR. |
| `ignoring Remote-User header from <ip>, which is not in server.trusted_proxies` | The request did not come from a trusted proxy: wrong CIDR, or someone is forging headers. |
| `no group maps to a role and default_role is empty` | Add the group to `group_roles` or set `default_role`. |
| `name collides with a local user` | See `link_local_users`. |
