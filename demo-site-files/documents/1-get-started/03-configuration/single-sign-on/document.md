# Single Sign-On

Wiki-Go supports two ways to sign in through an external identity provider. Both create normal wiki sessions, map external groups to wiki roles, and apply the same document access rules as local accounts.

## Choose a sign-in method

| | OpenID Connect | Trusted-proxy SSO |
| --- | --- | --- |
| Sign-in experience | Click **Sign in with SSO** on the wiki login page. | The reverse proxy authenticates the request before it reaches the wiki. |
| Identity source | Wiki-Go exchanges an authorization code with the provider and verifies its ID token. | Wiki-Go reads identity headers supplied by a trusted proxy. |
| Configuration section | `oidc` | `sso` |
| Provider setup | Register an OIDC client and callback URL. | Configure forward authentication and identity response headers. |
| Role/group refresh | At the next OIDC login; existing sessions can last up to 24 hours. | On requests carrying valid identity headers from the trusted proxy. |
| Deployment requirement | The wiki must reach the provider for discovery, keys, tokens, and userinfo. | The wiki must be reachable only through the trusted proxy, with identity headers controlled by that proxy. |

Use [OpenID Connect](/1-get-started/03-configuration/single-sign-on/openid-connect) when you want the wiki to handle the provider login flow. Use [Trusted-Proxy SSO](/1-get-started/03-configuration/single-sign-on/trusted-proxy) when your existing authentication gateway already signs users in and supplies identity headers. Configure one method first so you can verify its behavior independently.

## Configuration and local recovery

Add the relevant section to `data/config.yaml`, retain your existing `users` and `access_rules`, and restart Wiki-Go after editing the configuration file or environment. Both external sign-in methods are disabled by default.

Keep a local admin account with a strong password. The local `/login` page and `/api/login` password endpoint remain available in Wiki-Go; under a base path such as `/wiki`, use `/wiki/login`. A reverse proxy can still deny a request before it reaches the application, so its policies must allow the recovery route you intend to use.

By default, external usernames that collide with a local account are refused. Keep `link_local_users: false` unless you intentionally want to share account names. Existing local sessions take precedence over proxy-header sign-in. An existing OIDC session also takes precedence over proxy-header sign-in while OIDC remains active.

## Roles and document access

Both methods use `group_roles` to map external group names to `admin`, `editor`, or `viewer`. The highest matching role wins. `default_role: "viewer"` admits authenticated identities with no matching role group; `default_role: ""` refuses them. The setup examples use an explicit `wiki-users` viewer group and an empty default.

External groups are also copied into the wiki session for [path-based access rules](/1-get-started/07-security). Group names must match the configured rules exactly. Mapping someone to `editor` gives editing capabilities for documents they can access; mapping them to `admin` bypasses document access-rule restrictions for valid paths.

Disabling one external sign-in method revokes sessions created by that method. Local accounts and sessions created by the other method remain separate.
