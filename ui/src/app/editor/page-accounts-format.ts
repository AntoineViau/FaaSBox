import { readServerMessage } from '@/editor/files-format';

/**
 * What the Page access section prints when the server refuses: its short codes
 * turned into sentences. Pure functions, kept out of the component on the model
 * of files-format.ts, so it holds what it does rather than how each refusal
 * reads.
 */

export const SAVE_FAILED = 'The account could not be saved.';

/**
 * Why the server refused, as a sentence. It answers with a short code; the rule
 * behind it is spelled out here, where the user reads it.
 */
export function refusalMessage(e: unknown, fallback: string): string {
  switch (readServerMessage(e, '')) {
    case 'invalid username':
      return 'A username cannot be empty, contain ":" or a control character, or be longer than 255 bytes.';
    case 'invalid password':
      return 'A password cannot be empty or longer than 72 bytes.';
    case 'account not found':
      return 'This account no longer exists. The list below is the current one.';
  }
  return readServerMessage(e, fallback);
}
