/**
 * The clients' shared token, which the tests' Worker is still configured
 * with, as a deployment may be, and refuses (#338).
 */
export const RETIRED_TOKEN = "test-token-0123456789abcdef0123456789";

/** The operator's token the tests' Worker is configured with (ADR 0027). */
export const TEST_ADMIN_TOKEN = "test-admin-token-0123456789abcdef0123";

/** The secret the tests' Worker and Volume objects sign Chunk passes with (ADR 0046). */
export const TEST_CHUNK_PASS_KEY = "test-chunk-pass-key-0123456789abcdef0123";
