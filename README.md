
# FlareFS

A design for a Distributed File System built using Go and Cloudflare (Workers, Distributed Objects and R2)

**Client**: Go + FUSE (`cgofuse`)  
**Backend**: Cloudflare Workers, Durable Objects (DOs), R2

**Note:** This design was generated from a long running "conversation" on this topic with ChatGPT so there are some inconsistencies within the design document. 

---

## 🧭 Overview

This distributed file system enables globally distributed clients to mount a consistent virtual filesystem. It leverages Cloudflare's edge infrastructure to support familiar filesystem semantics including locking, atomic renames, consistent directory listings, and efficient access to file content via chunking.

---

## 🏗️ Architecture

### Components

| Component              | Role                                                                 |
|------------------------|----------------------------------------------------------------------|
| **Go Client (FUSE)**   | Mounts the filesystem, performs caching, chunking, and lock handling |
| **Cloudflare Workers** | Stateless router for requests to Durable Objects and R2              |
| **Durable Objects**    | Maintain consistent state and coordination for metadata and locks    |
| **Cloudflare R2**      | Stores chunked file content                                          |

---

## 📂 Filesystem Semantics

| Feature                          | Supported |
|----------------------------------|-----------|
| File/directory creation          | ✅        |
| File read/write/delete           | ✅        |
| Directory listing (`ReadDir`)    | ✅        |
| File/directory rename (`Rename`) | ✅        |
| Shared/exclusive locking         | ✅        |
| Client-side caching              | ✅        |
| Consistent metadata view         | ✅        |
| Permissions (`Chown/Chmod`)      | ❌        |
| Extended attributes (`Setxattr`) | ❌        |

---

## 🔧 Durable Object Types

### 1. Path Registry DO

A global index for mapping full paths to Metadata DOs. Eliminates recursive DO traversal and ensures O(1) path resolution.

#### Responsibilities
- Resolve paths like `/docs/reports` → Metadata DO ID
- Support directory rename by updating entries across paths

#### Schema
```sql
CREATE TABLE do_map (
  full_path TEXT PRIMARY KEY,
  do_id TEXT NOT NULL
);
CREATE INDEX idx_full_path ON do_map (full_path);
```

---

### 2. Metadata DO (Per Directory)

Each directory has its own DO responsible for managing metadata of its **direct** children (files or subdirectories).

#### Responsibilities
- Maintain file and subdirectory metadata
- Handle create/delete/move operations
- File to chunk mapping

#### Schema
```sql
CREATE TABLE entries (
  name TEXT PRIMARY KEY,
  type TEXT CHECK(type IN ('file', 'directory')) NOT NULL,
  size INTEGER,
  mtime INTEGER,
  atime INTEGER,
  ctime INTEGER
);
CREATE INDEX idx_entries_name ON entries (name);
CREATE TABLE chunks (
  name TEXT,
  chunk TEXT
);
CREATE INDEX idx_chunks_name ON chunks (name);
```

---

### 3. Locking DO

A centralized or sharded DO that coordinates locks for files and directories. Ensures consistent concurrent access.

#### Responsibilities
- Enforce exclusive/shared locking
- Track lease durations and lock holders
- Support WebSocket-based lock renewal

#### Schema
```sql
CREATE TABLE locks (
  path TEXT PRIMARY KEY,
  type TEXT CHECK(type IN ('file', 'directory')) NOT NULL,
  lock_mode TEXT CHECK(lock_mode IN ('shared', 'exclusive')) NOT NULL,
  client_id TEXT,
  expires_at INTEGER
);
```

---

## 🔐 Locking Semantics

| Operation                  | Lock Type  |
|----------------------------|------------|
| Read-only access, `ReadDir`| Shared     |
| Write/delete/rename        | Exclusive  |

- Locks have an expiration time (lease)
- Clients must refresh locks via WebSocket
- Conflicts result in denied lock acquisition and client cache invalidation

---

## ⚙️ Client Behavior

### Stat
1. Resolve Metadata DO via Path Registry DO
2. Retrieve metadata from Metadata DO

### File Open
1. Resolve full path via Path Registry DO
2. Acquire appropriate lock from Locking DO
3. Retrieve metadata from Metadata DO

### File Read
1. Resolve full path via Path Registry DO
2. Acquire appropriate lock from Locking DO
3. Retrieve metadata from Metadata DO
4. Retrieve chunks from R2

### File Write
1. Acquite exclusive lock
2. Chunk data and write to R2
3. Update metadata and chunk mapping in Metadata DO

### Directory Listing
1. Resolve path via Path Registry DO
2. Acquire shared lock
3. Read entries from corresponding Metadata DO

### Directory Rename (within same directory)
1. Resolve path via Path Registry DO
2. Acquire exclusive lock on directory
3. Update path for directory and children (in transaction) in Path Registry DO
4. Update Metadata DO to reflect new directory name

**Note:** Steps 3 and 4 must be journaled as these are not atomic.

### Directory Rename/Move (between directories)
1. Resolve parent source and target path via Path Registry DO
2. Acquire exclusive lock on directory
3. Update target Metadata DO to reflect move (ie now in that directory)
4. Update source Metadata DO to reflect move (ie no longer in that directory)
5. Update path for directory and children (in transaction) in Path Registry DO

**Note:** Steps 3-5 must be journaled as these are not atomic.

### File Rename (within same directory)
1. Resolve parent path Metadata DO via Path Registry DO
2. Acquire exclusive lock on file
3. Update name of file in Metadata DO

### File Rename/Move (between directories)
1. Resolve parent path Metadata DO of source and target via Path Registry DO
2. Acquire exclusive lock on file
3. Copy metadata from source to destination Metadata DO
4. Remove metadata from source Metadata DO

**Note:** Steps 3 and 4 must be journaled as these are not atomic.

---

## 🗃️ File Storage in R2

- Client chunks files before upload
- Chunks stored in R2 using content hashes
- Metadata DO stores list of chunk references for each file
- Client-side cache handles deduplication and read efficiency

### Chunking

Use FastCDC for file chunking with chunks named with content based hash so uploads to R2 do not require locking.

Concurrent uploads of the same chunk either:

1. Mean the same chunk is uploaded twice (worst case)
2. The second upload is skipped using a conditional upload (ie `env.R2.put(DATA, { onlyIf: { uploadedBefore: NOW } })`)

### Garbage Collection

Will initially not be implemented as keeping old chunks may allow exposing of "previous versions" of files if the schema of the Metadata DO is extended. 

---

## 🔄 Caching and Consistency

| Layer        | Strategy                                       |
|--------------|------------------------------------------------|
| Client       | TTL-based metadata cache + invalidation on lock denial |
| Workers      | Optional cache of DO ID for fast resolution    |
| Metadata DOs | Authoritative for direct children              |
| Path Registry DO | Authoritative for path resolution          |

---

## 💬 Communication

| Channel             | Format                |
|---------------------|-----------------------|
| Client ↔ Worker     | HTTP using Protocol Buffers |
| Worker ↔ DO         | Internal RPC          |
| Client ↔ Locking DO | WebSocket |
| Client ↔ Path Registry DO | WebSocket (possibly) |

---

## 🧱 Path Resolution Flow

### Example: `ReadDir("/docs/reports")`
1. Client sends request to Worker
2. Worker queries Path Registry DO → Metadata DO ID
3. Worker routes to Metadata DO
4. Locking DO grants shared lock
5. Metadata DO returns directory contents

### Example: `Rename("/docs/file1", "/archive/file1")`
1. Lock source and destination paths via Locking DO
2. Move entry between Metadata DOs
3. Update mappings in Path Registry DO
4. Commit journaled rename

---

## ✅ Summary

This design provides:
- O(1) path resolution via centralized Path Registry DO
- Fine-grained metadata management using per-directory DOs
- Strong consistency and correctness via a Locking DO
- Efficient data storage using chunked R2 and client-side hashing
- Compatibility with FUSE through the Go client

It is optimized for performance, scalability, and consistency in a distributed, multi-client environment.
