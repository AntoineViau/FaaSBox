#!/bin/bash

# Stop on error
set -e
cd "$(dirname "$0")/../.."

echo "🚀 Preparing local FaaSBox environment..."

# 1. Install UI dependencies
if [ ! -d "ui/node_modules" ]; then
    echo "📦 Installing Angular dependencies..."
    cd ui && npm install && cd ..
fi

# 2. Encryption key. It is kept next to the database it decrypts: a key minted
#    fresh on every launch would leave every secret written by the previous run
#    permanently unreadable, and the editor would answer 500 on its Environment
#    tab with no way back. Same directory means same lifetime — wiping pb_data
#    to reset the schema drops the key with the ciphertext it opens.
DEV_KEY_FILE="data/pb_data/.faasbox-dev-key"
if [ -n "$FAASBOX_ENCRYPTION_KEY" ]; then
    echo "🔑 Using FAASBOX_ENCRYPTION_KEY from the environment."
elif [ -s "$DEV_KEY_FILE" ]; then
    export FAASBOX_ENCRYPTION_KEY=$(cat "$DEV_KEY_FILE")
    echo "🔑 Using the development key stored in $DEV_KEY_FILE."
else
    echo "🔑 Generating a development FAASBOX_ENCRYPTION_KEY..."
    mkdir -p "$(dirname "$DEV_KEY_FILE")"
    # Assigned, then exported: "export X=$(...)" would hide a missing openssl
    # from set -e, and store an empty key.
    FAASBOX_ENCRYPTION_KEY=$(openssl rand -hex 32)
    export FAASBOX_ENCRYPTION_KEY
    (umask 077 && printf '%s' "$FAASBOX_ENCRYPTION_KEY" > "$DEV_KEY_FILE")
    echo "Stored in $DEV_KEY_FILE — it is gitignored, and reused by the next run."
fi

# 3. Public address. The OAuth authorization server publishes its issuer and the
#    URL of the resource it protects, and it refuses to guess either: without
#    this variable the OAuth routes are simply not mounted. Set it to the address
#    served below so a local run has the flow working without thinking about it.
export FAASBOX_PUBLIC_URL="${FAASBOX_PUBLIC_URL:-http://127.0.0.1:8080}"
echo "🌐 Public URL: $FAASBOX_PUBLIC_URL"

#    Public pages. A function opened by a public route is served on a host of
#    its own, never beside the editor: *.localhost resolves to this machine in
#    a browser, and curl reaches it with -H 'Host: pages.localhost:8080'.
#    No colon in the expansion, on purpose: FAASBOX_PAGES_URL= (empty) passed
#    to this script turns the pages off instead of falling back to the default,
#    which is how the disabled state is tried locally.
export FAASBOX_PAGES_URL="${FAASBOX_PAGES_URL-http://pages.localhost:8080}"
echo "📄 Pages URL: ${FAASBOX_PAGES_URL:-(off)}"

# 4. Remove previous build to detect fresh build completion
rm -f data/pb_public/index.html

# 5. Start Angular watch build in background
echo "📦 Starting Angular watch build..."
(cd ui && npx ng build --configuration=development --watch) &
NG_PID=$!
trap "kill $NG_PID 2>/dev/null" EXIT

# 6. Wait for initial build to complete
echo "⏳ Waiting for initial Angular build..."
while [ ! -f "data/pb_public/index.html" ]; do
    sleep 1
done

# 7. Start the server. SUPERUSER_EMAIL and SUPERUSER_PASSWORD passed to this
#    script reach it: it seeds the account on a database that has none, as in
#    production, and SUPERUSER_RESET=true imposes them again.
echo "🏁 Starting Go server at http://127.0.0.1:8080"
echo "---"
cd server && exec go run . serve --http=127.0.0.1:8080 --dir=../data/pb_data
