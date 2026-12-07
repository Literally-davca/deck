// Reusing saved sign-ins and naming new secrets.
export interface SignIn {
  board: string;
  item: string;
  name: string;
  type: string;
  field?: string;
  secret?: string;
  username?: string;
}

// First free name, so a second tile of the same service never overwrites the first one's password.
export function freeKey(base: string, taken: string[]): string {
  const clean = base.replace(/[^a-z0-9_]/gi, "_");
  let key = clean;
  for (let n = 2; taken.includes(key); n++) key = `${clean}_${n}`;
  return key;
}

// Where to write a new value: this tile's own secret when nothing else reads it, else a free one.
export function keyToWrite(ownRef: string, refsElsewhere: string[], base: string, taken: string[]): string {
  const own = /^\$\{secret:(.+)\}$/.exec(ownRef)?.[1];
  return own && !refsElsewhere.includes(ownRef) ? own : freeKey(base, taken);
}

// Distinct sign-ins that other tiles of the same widget type already use.
export function similarSignIns(all: SignIn[], type: string, board: string, item: string): SignIn[] {
  const seen = new Set<string>();
  return all.filter((s) => {
    const id = `${s.username || ""}|${s.secret || ""}`;
    if (s.type !== type || (s.board === board && s.item === item) || seen.has(id)) return false;
    seen.add(id);
    return true;
  });
}
