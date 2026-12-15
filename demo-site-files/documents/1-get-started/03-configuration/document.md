# Configuration

## Basic Settings

Configuration is stored in `data/config.yaml` and will be created automatically on first run with default values. You can modify this file to customize your wiki:

```yaml
server:
    host: "0.0.0.0"
    port: 8080
    # Public origin used for sitemap links and the browser search provider, for example https://wiki.example.com.
    public_url: ""
    # Serve the wiki from a URL subdirectory, for example "/wiki" for https://example.com/wiki/.
    # Leave empty to serve from the root of the host. A reverse proxy must forward the
    # subdirectory unchanged (do not strip it). Changing this requires a restart.
    base_path: ""
    # When set to true, allows cookies to be sent over non-HTTPS connections.
    # WARNING: Only enable this in trusted environments like a homelab
    # where HTTPS is not available. This reduces security by allowing
    # cookies to be transmitted in plain text.
    allow_insecure_cookies: true
    # Trust X-Forwarded-For and X-Real-IP only when the direct connection
    # comes from one of these proxy IP addresses or CIDR networks.
    # Leave empty when Wiki-Go is not behind a reverse proxy.
    # Standalone Nginx using proxy_pass http://127.0.0.1:PORT: ["127.0.0.1"]
    trusted_proxies: [""]
    # Enable native TLS. When true, application will run over HTTPS using the
    # supplied certificate and key paths.
    ssl: false
    ssl_cert: ""
    ssl_key: ""
wiki:
    root_dir: "data"
    documents_dir: "documents"
    title: "📚 Wiki-Go"
    owner: "wiki.example.com"
    notice: "Copyright :::year::: © All rights reserved."
    timezone: "America/Vancouver"
    private: false
    disable_comments: false
    disable_file_upload_checking: false
    enable_link_embedding: true
    hide_attachments: false
    disable_content_max_width: false
    always_open_children_in_sidebar: false
    max_versions: 10
    # Maximum file upload size in MB
    max_upload_size: 10
    # Default language for the wiki interface (en, es, etc.)
    language: en
    # Log level: debug, info, warn, error
    log_level: "info"
security:
    # cost factor for bcrypt password hashing
    passwordstrength: 14
    login_ban:
        # Enable protection against brute force login attacks
        enabled: true
        # Number of failed attempts before triggering a ban
        max_failures: 5
        # Time window in seconds for counting failures
        window_seconds: 180
        # Duration in seconds for the first ban
        initial_ban_seconds: 60
        # Maximum ban duration in seconds (24 hours)
        max_ban_seconds: 86400
users:
    - username: admin
      password: <bcrypt-hashed-password>
      role: admin
access_rules:
```

## Single Sign-On (Optional)

Wiki-Go uses local username/password login by default. Single sign-on (SSO) is optional and lets users sign in with an existing identity provider. Local password accounts still work when SSO is enabled, so keep a local admin account for recovery.

Choose the method that fits your setup:

| Method | Use it when |
| --- | --- |
| **OpenID Connect** | You want a **Sign in with SSO** button on the wiki login page. |
| **Trusted-proxy SSO** | Your reverse proxy already authenticates users and passes their identity to applications. |

Both methods are optional and disabled by default. Start with one method. Add its settings to `data/config.yaml`, keep your existing users and access rules, and restart Wiki-Go.

### OpenID Connect

Use an OIDC provider such as Authelia, Keycloak, or Authentik.

#### 1. Register Wiki-Go with your provider

Create a confidential client with these settings:

| Setting | Value |
| --- | --- |
| Client ID | `wikigo` |
| Flow | Authorization code |
| PKCE | S256 |
| Token endpoint authentication | `client_secret_basic` |
| Scopes | `openid profile email groups` |
| Callback URL | `https://wiki.example.com/api/oidc/callback` |

Save the generated client secret. Configure the provider to include the username and groups in its ID token or userinfo response.

#### 2. Configure Wiki-Go

Replace the example addresses and group names with your own:

```yaml
server:
    public_url: "https://wiki.example.com"
    allow_insecure_cookies: false
sso:
    enabled: false
oidc:
    enabled: true
    issuer: "https://auth.example.com"
    client_id: "wikigo"
    client_secret: ""
    scopes: ["openid", "profile", "email", "groups"]
    username_claim: "preferred_username"
    groups_claim: "groups"
    group_roles:
        "wiki-admins": "admin"
        "wiki-editors": "editor"
        "wiki-users": "viewer"
    default_role: ""
    link_local_users: false
```

Set the `WIKIGO_OIDC_CLIENT_SECRET` environment variable to the original client secret, not a provider-side hash. For Docker Compose, add this to the wiki service:

```yaml
environment:
    WIKIGO_OIDC_CLIENT_SECRET: "${WIKIGO_OIDC_CLIENT_SECRET:?Set the OIDC client secret}"
```

Restart Wiki-Go, open `/login`, and select **Sign in with SSO**. The wiki must be able to reach the provider. Avoid adding a separate forward-auth login in front of the OIDC login and callback routes.

If the wiki runs at `https://example.com/wiki/`, set `public_url: "https://example.com"` and `base_path: "/wiki"` under `server`. Register `https://example.com/wiki/api/oidc/callback` with the provider and open `/wiki/login`. Forward the `/wiki` prefix unchanged through your proxy.

### Trusted-proxy SSO

Use this method when a gateway such as Traefik with Authelia already authenticates requests.

#### 1. Configure your proxy

Have the proxy authenticate wiki requests and forward these verified headers:

- `Remote-User`: the authenticated username.
- `Remote-Groups`: comma-separated group names.

The proxy must replace client-supplied identity headers. Keep the wiki's backend port reachable only from the proxy. In Docker, use a private proxy network without publishing the wiki's port to the host.

For Traefik ForwardAuth, configure `authResponseHeaders` to include `Remote-User` and `Remote-Groups`, and attach that middleware to the wiki router. Your authentication service must return those headers after a successful login.

#### 2. Configure Wiki-Go

Replace `172.18.0.5` with the proxy address Wiki-Go actually sees. Prefer the exact proxy address; trusting a network range also trusts every host in that range.

```yaml
server:
    public_url: "https://wiki.example.com"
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

Restart Wiki-Go and open the wiki through the proxy. After the provider signs you in, Wiki-Go uses the supplied username and groups. For a `/wiki` deployment, also set `server.base_path: "/wiki"` and forward that prefix unchanged.

### Roles and local accounts

The examples allow only users in the listed groups. To admit other authenticated users as viewers, set `default_role: "viewer"`. If several groups match, the highest role wins. External groups also apply to the existing document access rules; group names must match exactly.

Keep `link_local_users: false` to avoid confusing external identities with local accounts that have the same username. A local password session takes precedence over proxy-header sign-in. Use `/login` for local password login, or `/wiki/login` under that base path; the proxy must allow access to your recovery route.

With OIDC, group changes take effect at the next OIDC login; existing sessions can last up to 24 hours. With trusted-proxy SSO, updated groups take effect on requests carrying valid identity headers. Requests without those headers can continue using an existing wiki session until it expires.

### Logout and disabling SSO

Wiki logout normally ends only the wiki session. To also sign out at the provider:

- **OIDC:** set `oidc.logout: true`. If the provider supports standard logout, register `https://wiki.example.com/login` as the post-logout return URL. Otherwise, also set `oidc.logout_url` to the provider's documented logout URL.
- **Trusted proxy:** set `sso.logout_url` to the provider's documented logout URL. Otherwise, the proxy may sign you straight back in.

Include the base path in provider return URLs when using one. Provider-initiated OIDC logout is not supported.

To disable a method, set its `enabled` value to `false` and restart. Sessions created by that method are revoked; local sessions remain valid. Removing required OIDC settings also makes OIDC inactive.

### Troubleshooting

| Problem | Check |
| --- | --- |
| No OIDC sign-in button | OIDC is enabled and issuer, client ID, and secret are set. |
| OIDC login fails | Provider callback URL, client secret, scopes, and wiki-to-provider connectivity. |
| Trusted-proxy login does nothing | Proxy address is trusted and verified identity headers reach Wiki-Go. |
| User is refused | Group mappings, `default_role`, and a possible local username collision. |
| Login returns 429 | Wait for `Retry-After`; clients sharing an IP share the OIDC login budget. |
| Login fails after a restart or long wait | Start a fresh OIDC login; pending flows expire and can be evicted at capacity. |
| Requests return 503 after disabling OIDC | Wiki-Go can write its session store to finish revoking sessions. |

## Customization

### Custom Favicon

LeoMoon Wiki-Go comes with default favicons, but you can easily replace them with your own:

1. To use custom favicons, place your files in the `data/static/` directory with the following names:
   - `favicon.ico` - Standard favicon format (used by older browsers)
   - `favicon.png` - PNG format favicon
   - `favicon.svg` - SVG format favicon (recommended for best quality at all sizes)

2. The application will automatically detect and use your custom favicon files without requiring a restart.

SVG format is recommended for favicons as it scales well to different sizes while maintaining crisp quality.

### Custom Logo (Optional)

You can add a custom logo to display in the sidebar above your wiki title:

1. Create a logo file in one of the supported formats:
   - `logo.svg` - SVG format (recommended for best quality)
   - `logo.png` - PNG format (alternative option)

2. Place the logo file in the `data/static/` directory.

3. The logo will automatically appear in the sidebar above your wiki title.

**Notes:**
- The logo is displayed at 120×120 pixels, but will maintain its aspect ratio
- SVG format is recommended for the best appearance at all screen sizes
- No configuration changes or application restart needed
- If no logo file is present, only the wiki title will be displayed
- If both logo.svg and logo.png exist, logo.svg will be used

### Global Banner (Optional)

You can add a banner image that will appear at the top of all documents:

1. Create a banner image in one of the supported formats:
   - `banner.png` - PNG format (recommended for best quality)
   - `banner.jpg` - JPG format (alternative option)

2. Place the banner file in the `data/static/` directory.

3. The banner will automatically appear at the top of all document content.

**Notes:**
- The banner is displayed with responsive width and a maximum height of 250px
- The banner maintains its aspect ratio while fitting different screen sizes
- No configuration changes or application restart needed
- To remove the banner, simply delete the file from the `data/static/` directory
- If both banner.png and banner.jpg exist, banner.png will be used

## User Management

LeoMoon Wiki-Go includes a user management system with different permission levels:

- **Admin users**: Can create, edit, and delete content, manage users, and change settings
- **Editor users**: Can create, edit, and delete content
- **Regular users**: Can view content (useful when in private mode)

The default admin credentials are:
- Username: `admin`
- Password: `admin`

It's recommended to change these credentials immediately after first login.
