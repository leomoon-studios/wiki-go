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

## Single Sign-On

Wiki-Go supports [OpenID Connect and trusted-proxy single sign-on](/1-get-started/03-configuration/single-sign-on). OpenID Connect adds a **Sign in with SSO** button and authenticates through your identity provider; trusted-proxy SSO accepts verified identity headers from an authentication gateway. Both methods support group-to-role mapping and the existing document access rules, while keeping local password accounts available.

See the [OpenID Connect setup guide](/1-get-started/03-configuration/single-sign-on/openid-connect) or the [Trusted-Proxy SSO setup guide](/1-get-started/03-configuration/single-sign-on/trusted-proxy) for configuration, proxy requirements, logout behavior, and troubleshooting.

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
