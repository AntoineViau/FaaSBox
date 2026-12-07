# 01 - Concepts

To effectively use FaaSBox, it's important to understand the core concepts and how they interact.

## The Execution Model

FaaSBox uses a **Stdin/Stdout** execution model. This is a classic Unix philosophy applied to serverless:

1.  **Trigger**: An HTTP request, a cron schedule, the server coming up, or an AI agent triggers a function.
2.  **Input**: An **envelope** describing the call is passed to the function's **stdin**, as JSON. The body sent by the caller is one of its fields.
3.  **Execution**: The Bun runtime executes the function (`index.ts`).
4.  **Output**: Anything the function writes to **stdout** is captured as the result.
5.  **Logs**: Anything written to **stderr** is captured as debug logs.

The envelope is what tells a function *how* it was called, not just what it was sent — the method and path of an HTTP request, the headers it carried, or the name of the trigger that fired it. See [The Input Envelope](03-writing-functions.md#the-input-envelope) for its exact shape.

This model makes functions extremely easy to test locally, by piping an envelope in:

```bash
echo '{"trigger":"http","method":"POST","path":"/invoke/hello","query":{},"headers":{},"body":"{\"name\":\"Alice\"}"}' | bun index.ts
```

## What a Function Is

In FaaSBox, a function is a **record**, not a folder you create. You write it in the editor, and what it holds is:

- A **name**, which is what `POST /invoke/{name}` addresses.
- An **entry point**, always `index.ts` — the code you edit in the **Script** tab.
- An optional **`package.json`** declaring npm dependencies.
- Any **secrets** it needs, encrypted at rest.

There is nothing to upload and no directory to lay out. The server does keep those files on disk to run them, but that copy is a cache it rebuilds from the database at every boot — see [Data Persistence](#data-persistence) below, and [10 - Deployment](10-deployment.md) for what that means for the directories you mount.

## Security Model

Security is baked into the platform at multiple levels:

### 1. Authentication (API Keys)
Access to functions is protected by API keys. These keys are:
- **Opaque**: Randomly generated strings.
- **Hashed**: Only the SHA-256 hash is stored. Even if the database is leaked, the keys remain safe.
- **Scoped**: A key can be restricted to specific functions.
- **Expiring**: Keys can have an optional expiration date.

### 2. Environment Isolation
Functions do not have access to the host's environment variables. We explicitly whitelist what is passed to the Bun subprocess:
- `FUNCTION_NAME`
- `NODE_ENV=production`
- `PATH`, `HOME`
- Any **Secrets** you've explicitly configured for that function.

### 3. Secrets (Encrypted Env Vars)
Sensitive data (like database URLs or third-party API keys) are stored in the `faasbox_functions` collection. When you save a secret:
1.  You enter it in plain text in the UI.
2.  The server encrypts it using **AES-256-GCM**.
3.  The plain text is discarded.
4.  At execution time, the server decrypts the secret and injects it into the function's environment.

Everything else the database holds of your work is encrypted the same way, under the same key: the code, the `package.json` and lockfile, the triggers and the execution logs. See [What Is Encrypted at Rest](06-api-keys-and-security.md#what-is-encrypted-at-rest) for the full inventory, and for what stays in the clear.

## Data Persistence

The **database is the single source of truth** for functions. All function code and metadata live in the `faasbox_functions` collection.

The file system holds what FaaSBox derives from it, so that Bun has something to run:
-  **DB to Disk (startup)**: At startup, all functions are restored from the database to the `functions/` directory on disk.
-  **DB to Disk (live)**: When you create, update, or delete a function via the UI, the changes are saved to the database and immediately synced to disk.

Functions are executed from disk by the Bun runtime, but the database is always the authoritative copy of the code. This means a container restart simply recreates the code from the database.

The rest of a function's folder is not in the database: what the function writes there, and the files you upload there for it to read. Those live on the disk only, and last as long as it does — see [Putting Files There](03-writing-functions.md#putting-files-there).

That derived copy is not read-only, though: a function may write into its own folder, and what it writes is the one thing the database cannot give back. See [Writing to It Yourself](03-writing-functions.md#writing-to-it-yourself) for what that affords and what it costs.
