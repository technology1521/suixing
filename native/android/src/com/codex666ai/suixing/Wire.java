package com.codex666ai.suixing;

import java.math.BigInteger;
import java.nio.ByteBuffer;
import java.nio.charset.StandardCharsets;
import java.security.GeneralSecurityException;
import java.security.KeyFactory;
import java.security.KeyPair;
import java.security.KeyPairGenerator;
import java.security.MessageDigest;
import java.security.SecureRandom;
import java.security.interfaces.ECPublicKey;
import java.security.spec.ECFieldFp;
import java.security.spec.ECGenParameterSpec;
import java.security.spec.ECParameterSpec;
import java.security.spec.ECPoint;
import java.security.spec.ECPublicKeySpec;
import java.security.spec.EllipticCurve;
import java.util.Arrays;
import java.util.Base64;
import java.util.Locale;
import java.util.regex.Pattern;

import javax.crypto.Cipher;
import javax.crypto.KeyAgreement;
import javax.crypto.Mac;
import javax.crypto.spec.GCMParameterSpec;
import javax.crypto.spec.SecretKeySpec;

/** Pure Java counterpart of internal/endpoint/crypto.go. No Android or JSON dependencies. */
public final class Wire {
    private Wire() {}

    private static final SecureRandom RANDOM = new SecureRandom();
    private static final Pattern ID = Pattern.compile("[0-9a-f]{32}");

    static boolean isId(String value) {
        return value != null && ID.matcher(value).matches();
    }

    static String hex(byte[] bytes) {
        String alphabet = "0123456789abcdef";
        StringBuilder output = new StringBuilder(2 * bytes.length);
        for (byte b : bytes) {
            output.append(alphabet.charAt((b & 0xff) >>> 4));
            output.append(alphabet.charAt(b & 0x0f));
        }
        return output.toString();
    }

    public static String randomHex(int bytes) {
        byte[] b = new byte[bytes];
        RANDOM.nextBytes(b);
        return hex(b);
    }

    public static String challenge(String verifier) throws GeneralSecurityException {
        return hex(MessageDigest.getInstance("SHA-256")
                .digest(verifier.getBytes(StandardCharsets.UTF_8)));
    }

    public static KeyPair generate() throws GeneralSecurityException {
        KeyPairGenerator generator = KeyPairGenerator.getInstance("EC");
        generator.initialize(new ECGenParameterSpec("secp256r1"), RANDOM);
        return generator.generateKeyPair();
    }

    private static void put32(byte[] to, int position, BigInteger coordinate) {
        byte[] signed = coordinate.toByteArray();
        int size = Math.min(32, signed.length);
        System.arraycopy(signed, signed.length - size, to, position + 32 - size, size);
    }

    /** Base64 SEC 1 uncompressed point, not SubjectPublicKeyInfo. */
    public static String publicKey(KeyPair pair) {
        ECPoint point = ((ECPublicKey) pair.getPublic()).getW();
        byte[] bytes = new byte[65];
        bytes[0] = 4;
        put32(bytes, 1, point.getAffineX());
        put32(bytes, 33, point.getAffineY());
        return Base64.getEncoder().encodeToString(bytes);
    }

    private static ECPoint decodePoint(ECParameterSpec params, String encoded)
            throws GeneralSecurityException {
        if (encoded == null || encoded.length() != 88) throw new GeneralSecurityException();
        byte[] bytes = Base64.getDecoder().decode(encoded);
        if (bytes.length != 65 || bytes[0] != 4) throw new GeneralSecurityException();
        BigInteger x = new BigInteger(1, Arrays.copyOfRange(bytes, 1, 33));
        BigInteger y = new BigInteger(1, Arrays.copyOfRange(bytes, 33, 65));
        EllipticCurve curve = params.getCurve();
        BigInteger p = ((ECFieldFp) curve.getField()).getP();
        if (x.compareTo(p) >= 0 || y.compareTo(p) >= 0 ||
                !y.pow(2).mod(p).equals(x.pow(3).add(curve.getA().multiply(x)).add(curve.getB()).mod(p))) {
            throw new GeneralSecurityException();
        }
        return new ECPoint(x, y);
    }

    private static byte[] hmac(byte[] key, byte[] message) throws GeneralSecurityException {
        Mac mac = Mac.getInstance("HmacSHA256");
        mac.init(new SecretKeySpec(key, "HmacSHA256"));
        return mac.doFinal(message);
    }

    private static byte[] expand(byte[] extracted, String info) throws GeneralSecurityException {
        return hmac(extracted, (info + "\001").getBytes(StandardCharsets.UTF_8));
    }

    public static final class Pairing {
        /** First 32 bytes are the request key, last 32 the response key. */
        public final byte[] keys;
        public final String code;

        private Pairing(byte[] extracted) throws GeneralSecurityException {
            keys = new byte[64];
            ByteBuffer.wrap(keys).put(expand(extracted, "up")).put(expand(extracted, "down"));
            long number = ByteBuffer.wrap(expand(extracted, "check")).getInt() & 0xffffffffL;
            code = String.format(Locale.ROOT, "%06d", number % 1000000);
        }
    }

    public static Pairing derive(KeyPair local, String peer, String id, long owner)
            throws GeneralSecurityException {
        if (!isId(id) || owner <= 0) throw new GeneralSecurityException();
        ECParameterSpec params = ((ECPublicKey) local.getPublic()).getParams();
        ECPublicKeySpec publicSpec = new ECPublicKeySpec(decodePoint(params, peer), params);
        KeyAgreement agree = KeyAgreement.getInstance("ECDH");
        agree.init(local.getPrivate());
        agree.doPhase(KeyFactory.getInstance("EC").generatePublic(publicSpec), true);
        byte[] shared = agree.generateSecret();
        byte[] extracted = null;
        try {
            byte[] salt = ("mobile-v1|" + owner + "|" + id).getBytes(StandardCharsets.UTF_8);
            extracted = hmac(salt, shared);
            return new Pairing(extracted);
        } finally {
            Arrays.fill(shared, (byte) 0);
            if (extracted != null) Arrays.fill(extracted, (byte) 0);
        }
    }

    private static Cipher cipher(int mode, byte[] keys, String id, String session, String rid,
                                 long at, byte[] iv) throws GeneralSecurityException {
        if (keys.length != 64 || !isId(id) || !isId(session) || !isId(rid) || at <= 0) {
            throw new GeneralSecurityException();
        }
        boolean outbound = mode == Cipher.ENCRYPT_MODE;
        String type = outbound ? "request" : "response";
        String aad = "v1|" + type + "|" + id + "|" + session + "|" + rid + "|" + at;
        Cipher cipher = Cipher.getInstance("AES/GCM/NoPadding");
        cipher.init(mode, new SecretKeySpec(keys, outbound ? 0 : 32, 32, "AES"),
                new GCMParameterSpec(128, iv));
        cipher.updateAAD(aad.getBytes(StandardCharsets.UTF_8));
        return cipher;
    }

    public static String seal(byte[] keys, String id, String session, String rid, long at,
                              byte[] request) throws GeneralSecurityException {
        if (request.length > 47000) throw new GeneralSecurityException();
        byte[] iv = new byte[12];
        RANDOM.nextBytes(iv);
        byte[] body = cipher(Cipher.ENCRYPT_MODE, keys, id, session, rid, at, iv).doFinal(request);
        byte[] box = ByteBuffer.allocate(iv.length + body.length).put(iv).put(body).array();
        return Base64.getEncoder().encodeToString(box);
    }

    /** Authenticate using the original request headers, never values supplied by the peer. */
    public static byte[] open(byte[] keys, String id, String session, String rid, long at,
                              String box) throws GeneralSecurityException {
        if (box == null || box.length() > (3 << 20)) throw new GeneralSecurityException();
        byte[] bytes = Base64.getDecoder().decode(box);
        if (bytes.length < 28) throw new GeneralSecurityException();
        return cipher(Cipher.DECRYPT_MODE, keys, id, session, rid, at, Arrays.copyOf(bytes, 12))
                .doFinal(bytes, 12, bytes.length - 12);
    }
}
