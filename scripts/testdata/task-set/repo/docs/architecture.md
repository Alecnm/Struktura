# Task fixture architecture

The fixture keeps three core entry points: `Target`, `Render`, and `Encode`.
Requests enter through the API package and leave through the infrastructure
package. Comments and documentation intentionally mention the entry points so
plain text search finds extra candidates that are not code references.
