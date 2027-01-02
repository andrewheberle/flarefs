# Metadata calls go over the Session's WebSocket

Status: built. Decided 3 December 2026.

Each **Session** holds one hibernating WebSocket to its **Volume**'s object, and it carries the metadata calls as well as pushed invalidations. Spike S1 found the WebSocket faster and much steadier than HTTP from Perth (p99 54-80 ms against 85-91 ms), and incoming WebSocket messages are billed at a twentieth of a request.

## Considered Options

- **Request/response over HTTP with Connect RPC, using the WebSocket for pushes only.** The design review first suggested it as a simpler start, since Connect RPC has Go and TypeScript implementations. Dropped for its slower tail, and because every call would also pass through the Worker.
