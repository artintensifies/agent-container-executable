package nextjs

const acxAuthHelperSource = `import { createHmac, timingSafeEqual } from "node:crypto";

export type AcxIdentity = {
  userId: string;
  clientId: string;
  tokenId: string;
  scopes: ReadonlySet<string>;
};

type AcxIdentityClaims = {
  iss: string;
  aud: string;
  sub: string;
  azp: string;
  jti: string;
  scopes: string[];
  iat: number;
  exp: number;
};

export function hasAcxIdentityHeaders(headers: Pick<Headers, "get">): boolean {\n  return headers.get("x-acx-identity") !== null || headers.get("x-acx-signature") !== null;\n}\n\nexport function verifyAcxIdentity(headers: Pick<Headers, "get">): AcxIdentity | null {
  const payload = headers.get("x-acx-identity");
  const signature = headers.get("x-acx-signature");
  const secret = process.env.ACX_IDENTITY_SHARED_SECRET;
  const expectedAudience = process.env.ACX_MCP_RESOURCE;

  if (!payload || !signature || !secret || !expectedAudience) return null;
  if (payload.length > 8192 || secret.length < 32) return null;

  try {
    const expected = createHmac("sha256", secret).update(payload).digest();
    const received = Buffer.from(signature, "base64url");
    if (received.length !== expected.length || !timingSafeEqual(received, expected)) return null;

    const claims = JSON.parse(Buffer.from(payload, "base64url").toString("utf8")) as AcxIdentityClaims;
    const now = Math.floor(Date.now() / 1000);

    if (
      claims.iss !== "acx" ||
      claims.aud !== expectedAudience ||
      typeof claims.sub !== "string" ||
      claims.sub.length === 0 ||
      typeof claims.azp !== "string" ||
      claims.azp.length === 0 ||
      typeof claims.jti !== "string" ||
      !Array.isArray(claims.scopes) ||
      !claims.scopes.every((scope) => typeof scope === "string") ||
      !Number.isInteger(claims.iat) ||
      !Number.isInteger(claims.exp) ||
      claims.iat > now + 5 ||
      now - claims.iat > 35 ||
      claims.exp <= now ||
      claims.exp - claims.iat > 30
    ) {
      return null;
    }

    return {
      userId: claims.sub,
      clientId: claims.azp,
      tokenId: claims.jti,
      scopes: new Set(claims.scopes),
    };
  } catch {
    return null;
  }
}
`;
