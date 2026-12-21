package com.codex666ai.suixing;

import org.json.JSONObject;
import java.io.ByteArrayInputStream;
import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.nio.charset.StandardCharsets;
import java.security.KeyPair;
import java.security.KeyPairGenerator;
import java.security.Signature;
import java.util.Arrays;
import java.util.Base64;

/** No network or release signing key needed. */
public final class UpdateTest {
    private static final String SHA = "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad";
    private static final byte[] APK = bytes("abc");

    private static byte[] bytes(String text) { return text.getBytes(StandardCharsets.UTF_8); }

    private static byte[] sign(KeyPair key, int size, boolean tamper) throws Exception {
        String payload = "{\n  \"version\":\"1.6.0\",\"build\":8,\"notes\":\"更新说明\","
                + "\"files\":{\"Suixing.apk\":{\"size\":" + size + ",\"sha256\":\"" + SHA + "\"}}}";
        Signature signer = Signature.getInstance("SHA256withRSA");
        signer.initSign(key.getPrivate());
        signer.update(bytes(payload));
        if (tamper) payload = payload.replace("1.6.0", "1.9.0");
        return bytes(new JSONObject().put("payload", Base64.getEncoder().encodeToString(bytes(payload)))
                .put("signature", Base64.getEncoder().encodeToString(signer.sign())).toString());
    }

    private interface Action { void run() throws Exception; }

    private static void reject(Action action) throws Exception {
        try { action.run(); }
        catch (SecurityException | IOException expected) { return; }
        throw new AssertionError("accepted invalid update");
    }

    private static void copy(SignedUpdate release, byte[] input) throws Exception {
        ByteArrayOutputStream out = new ByteArrayOutputStream();
        int[] progress = {0};
        release.copyVerified(new ByteArrayInputStream(input), out, percent -> progress[0] = percent);
        if (!Arrays.equals(input, out.toByteArray()) || progress[0] != 100) throw new AssertionError();
    }

    public static void main(String[] args) throws Exception {
        KeyPairGenerator generator = KeyPairGenerator.getInstance("RSA");
        generator.initialize(2048);
        KeyPair key = generator.generateKeyPair();
        byte[] pub = key.getPublic().getEncoded();
        byte[] valid = sign(key, 3, false);
        SignedUpdate release = SignedUpdate.verify(valid, pub);
        if (!"1.6.0".equals(release.version) || release.build != 8 || release.size != 3
                || !"更新说明".equals(release.notes)) throw new AssertionError();
        if (!release.newerThan("1.5.10", 7) || release.newerThan("1.5.10", 8)
                || release.newerThan("1.6.0", 7) || release.newerThan("1.10.0", 7)
                || release.newerThan("0.8", 5)) throw new AssertionError("downgrade protection");
        copy(release, APK);
        reject(() -> SignedUpdate.verify(sign(key, 3, true), pub));
        reject(() -> SignedUpdate.verify(valid, generator.generateKeyPair().getPublic().getEncoded()));
        reject(() -> SignedUpdate.verify(new byte[65537], pub));
        reject(() -> SignedUpdate.verify(sign(key, 0, false), pub));
        reject(() -> SignedUpdate.verify(sign(key, Integer.MAX_VALUE, false), pub));
        reject(() -> copy(release, bytes("ab")));
        reject(() -> copy(release, bytes("abcd")));
        reject(() -> copy(release, bytes("abd")));
        System.out.println("PASS signed release, modified payload, wrong key, size limits, truncated or altered APK");
    }
}
