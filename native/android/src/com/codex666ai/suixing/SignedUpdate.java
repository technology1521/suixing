package com.codex666ai.suixing;

import org.json.JSONObject;
import javax.net.ssl.HttpsURLConnection;
import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.InterruptedIOException;
import java.io.OutputStream;
import java.net.URL;
import java.nio.charset.StandardCharsets;
import java.security.KeyFactory;
import java.security.MessageDigest;
import java.security.Signature;
import java.security.interfaces.RSAPublicKey;
import java.security.spec.X509EncodedKeySpec;
import java.util.Base64;
import java.util.function.IntConsumer;

/** Updates always come from the release service, independent of the paired computer. */
final class SignedUpdate {
    private static final String BASE = "https://suixing.codex666ai.com/mobile/";
    private static final String APK = "Suixing.apk";
    private static final int MAX_MANIFEST = 64 * 1024;
    private static final int MAX_APK = 64 * 1024 * 1024;
    final String version, notes;
    final long build, size;
    private final String sha256;

    private SignedUpdate(JSONObject release) throws Exception {
        JSONObject file = release.getJSONObject("files").getJSONObject(APK);
        version = release.getString("version");
        build = Long.parseLong(release.getString("build"));
        notes = release.optString("notes").trim();
        size = Long.parseLong(file.getString("size"));
        sha256 = file.getString("sha256");
        if (!validVersion(version) || notes.getBytes(StandardCharsets.UTF_8).length > 4096
                || build <= 0 || build > Integer.MAX_VALUE || size <= 0 || size > MAX_APK
                || !sha256.matches("[0-9a-f]{64}")) {
            throw new IOException("更新信息无效");
        }
    }

    private static boolean validVersion(String version) {
        if (version == null || version.length() > 26) return false;
        String[] parts = version.split("[.]", -1);
        if (parts.length != 3) return false;
        for (String part : parts) {
            if (!part.matches("0|[1-9][0-9]{0,7}") || Integer.parseInt(part) >= (1 << 24)) return false;
        }
        return true;
    }

    boolean newerThan(String current, long currentBuild) {
        if (build <= currentBuild || !validVersion(current)) return false;
        String[] incoming = version.split("[.]"), installed = current.split("[.]");
        for (int i = 0; i < 3; i++) {
            int diff = Integer.parseInt(incoming[i]) - Integer.parseInt(installed[i]);
            if (diff != 0) return diff > 0;
        }
        return false;
    }

    static SignedUpdate verify(byte[] envelope, byte[] publicKey) throws Exception {
        if (envelope.length > MAX_MANIFEST) throw new IOException("更新信息过大");
        JSONObject outer = new JSONObject(new String(envelope, StandardCharsets.UTF_8));
        byte[] payload = Base64.getDecoder().decode(outer.getString("payload"));
        byte[] signature = Base64.getDecoder().decode(outer.getString("signature"));
        Signature verifier = Signature.getInstance("SHA256withRSA");
        RSAPublicKey key = (RSAPublicKey)KeyFactory.getInstance("RSA")
                .generatePublic(new X509EncodedKeySpec(publicKey));
        if (key.getModulus().bitLength() < 2048) throw new SecurityException("更新公钥无效");
        verifier.initVerify(key);
        verifier.update(payload);
        if (!verifier.verify(signature)) throw new SecurityException("更新信息签名无效");
        return new SignedUpdate(new JSONObject(new String(payload, StandardCharsets.UTF_8)));
    }

    private static HttpsURLConnection connect(String path) throws IOException {
        HttpsURLConnection conn = (HttpsURLConnection)new URL(BASE + path).openConnection();
        conn.setInstanceFollowRedirects(false);
        conn.setUseCaches(false);
        conn.setConnectTimeout(10000);
        conn.setReadTimeout(15000);
        conn.setRequestProperty("Accept-Encoding", "identity");
        conn.setRequestProperty("Cache-Control", "no-cache");
        return conn;
    }

    private static InputStream stream(HttpsURLConnection conn, long max) throws IOException {
        if (conn.getResponseCode() != 200 || conn.getContentLengthLong() > max) {
            throw new IOException("更新服务暂时不可用");
        }
        return conn.getInputStream();
    }

    static SignedUpdate check(InputStream key) throws Exception {
        HttpsURLConnection conn = connect("updates.json");
        try (InputStream in = stream(conn, MAX_MANIFEST)) {
            return verify(read(in), read(key));
        } finally {
            conn.disconnect();
        }
    }

    private static byte[] read(InputStream input) throws IOException {
        ByteArrayOutputStream out = new ByteArrayOutputStream();
        byte[] buffer = new byte[4096];
        long started = System.nanoTime();
        for (int n; (n = input.read(buffer)) != -1;) {
            if (out.size() + n > MAX_MANIFEST) throw new IOException("更新信息过大");
            if (Thread.currentThread().isInterrupted() || System.nanoTime() - started > 30000000000L)
                throw new InterruptedIOException();
            out.write(buffer, 0, n);
        }
        return out.toByteArray();
    }

    void download(OutputStream out, IntConsumer progress) throws Exception {
        HttpsURLConnection conn = connect("downloads/" + APK);
        try (InputStream in = stream(conn, size)) {
            long length = conn.getContentLengthLong();
            if (length >= 0 && length != size) throw new SecurityException("安装包大小不符");
            copyVerified(in, out, progress);
        } finally {
            conn.disconnect();
        }
    }

    void copyVerified(InputStream in, OutputStream out, IntConsumer progress) throws Exception {
        MessageDigest digest = MessageDigest.getInstance("SHA-256");
        byte[] buffer = new byte[32768];
        long total = 0, started = System.nanoTime();
        int percent = -1;
        for (int n; (n = in.read(buffer)) != -1;) {
            if (Thread.currentThread().isInterrupted() || System.nanoTime() - started > 300000000000L)
                throw new InterruptedIOException();
            total += n;
            if (total > size) throw new SecurityException("安装包过大");
            digest.update(buffer, 0, n);
            out.write(buffer, 0, n);
            int next = (int)(total * 100 / size);
            if (next != percent) progress.accept(percent = next);
        }
        StringBuilder hex = new StringBuilder();
        for (byte b : digest.digest()) {
            hex.append(Character.forDigit((b & 255) >> 4, 16));
            hex.append(Character.forDigit(b & 15, 16));
        }
        if (total != size || !sha256.contentEquals(hex)) throw new SecurityException("安装包校验失败");
    }
}
