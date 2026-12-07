import { api } from "./api";

export interface PasskeyInfo {
  id: string;
  name: string;
  created_at: string;
  last_used_at?: string;
}

function b64urlToBuf(input: string): ArrayBuffer {
  const padded = input.replace(/-/g, "+").replace(/_/g, "/") + "=".repeat((4 - (input.length % 4)) % 4);
  const bin = atob(padded);
  const bytes = new Uint8Array(bin.length);
  for (let i = 0; i < bin.length; i++) {
    bytes[i] = bin.charCodeAt(i);
  }
  return bytes.buffer;
}

function bufToB64url(buf: ArrayBuffer): string {
  const bytes = new Uint8Array(buf);
  let bin = "";
  for (let i = 0; i < bytes.length; i++) {
    bin += String.fromCharCode(bytes[i]);
  }
  return btoa(bin).replace(/\+/g, "-").replace(/\//g, "_").replace(/=+$/, "");
}

function assertWebAuthn(): void {
  if (typeof window === "undefined" || typeof window.PublicKeyCredential === "undefined" || !navigator.credentials) {
    throw new Error("Passkeys require a secure context (HTTPS or localhost) and a WebAuthn-capable browser.");
  }
}

export async function registerPasskey(friendlyName: string): Promise<void> {
  assertWebAuthn();
  const begin = await api<{ challenge_id: string; options: { publicKey: Record<string, any> } }>(
    "/api/auth/passkey/register/begin",
    { method: "POST" }
  );
  const pk = begin.options.publicKey;
  const publicKey: PublicKeyCredentialCreationOptions = {
    ...(pk as unknown as PublicKeyCredentialCreationOptions),
    challenge: b64urlToBuf(pk.challenge),
    user: {
      ...pk.user,
      id: b64urlToBuf(pk.user.id),
    },
    excludeCredentials: Array.isArray(pk.excludeCredentials)
      ? pk.excludeCredentials.map(
          (c: { type: PublicKeyCredentialType; id: string; transports?: AuthenticatorTransport[] }): PublicKeyCredentialDescriptor => ({
            ...c,
            id: b64urlToBuf(c.id),
          })
        )
      : undefined,
  };
  const cred = (await navigator.credentials.create({ publicKey })) as PublicKeyCredential | null;
  if (!cred) {
    throw new Error("Passkey creation cancelled.");
  }
  const resp = cred.response as AuthenticatorAttestationResponse & { getTransports?: () => string[] };
  const payload = {
    id: cred.id,
    rawId: bufToB64url(cred.rawId),
    type: cred.type,
    response: {
      attestationObject: bufToB64url(resp.attestationObject),
      clientDataJSON: bufToB64url(resp.clientDataJSON),
      ...(typeof resp.getTransports === "function" ? { transports: resp.getTransports() } : {}),
    },
  };
  const q = new URLSearchParams({
    challenge_id: begin.challenge_id,
    name: friendlyName.trim() || "Passkey",
  });
  await api(`/api/auth/passkey/register/finish?${q.toString()}`, {
    method: "POST",
    body: JSON.stringify(payload),
  });
}

export async function loginWithPasskey(username: string): Promise<void> {
  assertWebAuthn();
  const u = username.trim();
  if (!u) {
    throw new Error("Enter your username to sign in with a passkey.");
  }
  const begin = await api<{ challenge_id: string; options: { publicKey: Record<string, any> } }>(
    "/api/auth/passkey/login/begin",
    {
      method: "POST",
      body: JSON.stringify({ username: u }),
    }
  );
  const pk = begin.options.publicKey;
  const publicKey: PublicKeyCredentialRequestOptions = {
    ...pk,
    challenge: b64urlToBuf(pk.challenge),
    allowCredentials: Array.isArray(pk.allowCredentials)
      ? pk.allowCredentials.map(
          (c: { type: PublicKeyCredentialType; id: string; transports?: AuthenticatorTransport[] }): PublicKeyCredentialDescriptor => ({
            ...c,
            id: b64urlToBuf(c.id),
          })
        )
      : undefined,
  };
  const cred = (await navigator.credentials.get({ publicKey })) as PublicKeyCredential | null;
  if (!cred) {
    throw new Error("Passkey sign-in cancelled.");
  }
  const resp = cred.response as AuthenticatorAssertionResponse;
  const payload = {
    id: cred.id,
    rawId: bufToB64url(cred.rawId),
    type: cred.type,
    response: {
      authenticatorData: bufToB64url(resp.authenticatorData),
      clientDataJSON: bufToB64url(resp.clientDataJSON),
      signature: bufToB64url(resp.signature),
      userHandle: resp.userHandle ? bufToB64url(resp.userHandle) : null,
    },
  };
  await api(`/api/auth/passkey/login/finish?challenge_id=${encodeURIComponent(begin.challenge_id)}`, {
    method: "POST",
    body: JSON.stringify(payload),
  });
}
