package com.codex666ai.suixing;

import android.content.Context;

import org.json.JSONArray;
import org.json.JSONObject;

import java.nio.charset.StandardCharsets;
import java.security.KeyPair;
import java.security.MessageDigest;
import java.util.Arrays;
import java.util.Base64;
import java.util.HashMap;
import java.util.List;
import java.util.Map;
import java.util.concurrent.TimeUnit;
import java.util.function.Consumer;
import java.util.function.IntConsumer;
import java.util.concurrent.atomic.AtomicBoolean;

/** The UI invokes network operations on a worker. The process-wide lock protects
 * session transitions across Activity recreation, never network waits. */
public final class MobileClient {
    private static final Object LOCK = new Object();
    private static long generation;
    private static DemoData demoData;
    private static Auth current;
    private static final Map<String, String> transports = new HashMap<>();
    private final WireVault vault;

    public MobileClient(Context context) {
        vault = new WireVault(context);
    }

    static final class Notice extends Exception {
        private static final long serialVersionUID = 1L;
        final int status;

        Notice(String message) { this(0, message); }
        Notice(int status, String message) {
            super(message);
            this.status = status;
        }
    }

    private static final class Auth {
        final String site;
        final String origin;
        final String token;
        final String prefix;
        final long owner;
        final long revision;

        Auth(WireHttp.Address address, String prefix, String token, long revision) throws Exception {
            if (!token.matches("sx2_[0-9a-f]{64}")) {
                throw new Notice("连接信息已损坏，请移除该服务后重新配对。");
            }
            this.site = address.site;
            this.origin = address.origin;
            this.prefix = prefix;
            this.token = token;
            this.revision = revision;
            owner = 1L + Long.parseLong(Wire.challenge(token).substring(0, 13), 16);
        }

        String slot(String deviceId) throws Exception {
            return prefix + "device." + Wire.challenge(deviceId);
        }
    }

    private static long now() { return System.currentTimeMillis() / 1000; }

    private static void check(Auth snapshot) throws Notice {
        if (snapshot == null || current != snapshot || snapshot.revision != generation) {
            throw new Notice("连接已切换，请重新打开。");
        }
    }

    private static void invalidate() {
        generation++;
        current = null;
        demoData = null;
        transports.clear();
    }

    private static JSONObject object(String data) throws Notice {
        try { return new JSONObject(data); }
        catch (Exception ignored) { throw new Notice("返回内容无效，请检查服务和连接器版本。"); }
    }

    private static JSONObject value(String key, Object value) throws Notice {
        try { return new JSONObject().put(key, value); }
        catch (Exception ignored) { throw new Notice("请求格式不正确，请重试。"); }
    }

    private static byte[] encode(JSONObject object) {
        return object.toString().getBytes(StandardCharsets.UTF_8);
    }

    private static String prefix(String site) throws Exception {
        return "site." + Wire.challenge(site) + ".";
    }

    private String identity(String prefix) throws Notice {
        byte[] bytes = vault.get(prefix + "identity");
        try { return new String(bytes, StandardCharsets.US_ASCII); }
        finally { Arrays.fill(bytes, (byte) 0); }
    }

    public static String parseSite(String input) throws Notice { return WireHttp.parse(input).site; }

    public static String parseCode(String input) throws Notice { return WireHttp.parse(input).code; }

    public String site() {
        synchronized (LOCK) { return demoData == null ? vault.site() : ""; }
    }

    public boolean signedIn() {
        synchronized (LOCK) { return demoData != null || !vault.site().isEmpty(); }
    }

    public List<String> savedSites() {
        synchronized (LOCK) { return vault.savedSites(); }
    }

    public String setSite(String input) throws Exception {
        WireHttp.Address address = WireHttp.parse(input);
        String prefix = prefix(address.site);
        synchronized (LOCK) {
            if (current != null && current.site.equals(address.site)) return address.code;
            boolean existed = vault.has(prefix + "identity");
            String token = existed ? identity(prefix) : "sx2_" + Wire.randomHex(32);
            Auth next = new Auth(address, prefix, token, generation + 1);
            byte[] secret = existed ? null : token.getBytes(StandardCharsets.US_ASCII);
            try { vault.select(address.site, prefix, secret); }
            finally { if (secret != null) Arrays.fill(secret, (byte) 0); }
            invalidate();
            current = next;
            return address.code;
        }
    }

    public void removeSite(String input) throws Exception {
        String site = parseSite(input);
        synchronized (LOCK) {
            boolean active = site.equals(vault.site()) && demoData == null;
            vault.deleteSite(site, prefix(site));
            if (active) invalidate();
        }
    }

    public void demo() {
        synchronized (LOCK) {
            invalidate();
            demoData = new DemoData();
        }
    }

    public void logout() throws Exception {
        synchronized (LOCK) {
            vault.clearSelection();
            invalidate();
        }
    }

    private Auth authorization() throws Exception {
        synchronized (LOCK) {
            if (current == null) {
                String site = vault.site();
                if (site.isEmpty() || !site.equals(parseSite(site))) throw new Notice("请先连接电脑。");
                String prefix = prefix(site);
                current = new Auth(WireHttp.parse(site), prefix, identity(prefix), generation);
            }
            return current;
        }
    }

    private String request(Auth auth, String endpoint, JSONObject payload) throws Notice {
        synchronized (LOCK) { check(auth); }
        try {
            return WireHttp.post(auth.site, endpoint, auth.token, payload);
        } finally {
            synchronized (LOCK) { check(auth); }
        }
    }

    public JSONObject account() throws Exception {
        synchronized (LOCK) {
            if (demoData != null) return demoData.account();
            Auth auth = authorization();
            return value("id", auth.owner).put("name", auth.origin).put("demo", false);
        }
    }

    public JSONArray devices() throws Exception {
        Auth auth;
        synchronized (LOCK) {
            if (demoData != null) return demoData.devices();
            auth = authorization();
        }
        return devices(auth);
    }

    private JSONArray devices(Auth auth) throws Exception {
        String data = request(auth, "devices", new JSONObject());
        try {
            JSONArray devices = new JSONArray(data);
            Map<String, String> online = new HashMap<>();
            for (int i = 0; i < devices.length(); i++) {
                JSONObject device = devices.getJSONObject(i);
                String id = device.getString("id");
                if (!Wire.isId(id)) throw new Notice("设备信息无效。");
                device.put("paired", vault.has(auth.slot(id)));
                String session = device.optString("session", "");
                if (device.optBoolean("online") && Wire.isId(session)) online.put(id, session);
                else device.put("online", false);
            }
            synchronized (LOCK) {
                check(auth);
                transports.clear();
                transports.putAll(online);
            }
            return devices;
        } catch (Notice known) { throw known; }
        catch (Exception ignored) { throw new Notice("无法读取设备列表，请稍后重试。"); }
    }

    public JSONObject pair(String code, Consumer<String> onStatus) throws Exception {
        Auth auth;
        synchronized (LOCK) {
            if (demoData != null) throw new Notice("退出演示后即可连接自己的电脑。");
            auth = authorization();
        }
        String digits = code == null ? "" : code.replaceAll("[\\s-]", "");
        if (!digits.matches("[0-9]{12}")) throw new Notice("请输入电脑显示的 12 位配对码。");
        String id;
        String checkCode;
        try {
            KeyPair local = Wire.generate();
            JSONObject claim = value("code", digits).put("public", Wire.publicKey(local));
            JSONObject peer = object(request(auth, "claim", claim));
            id = peer.getString("id");
            if (peer.optLong("owner") != auth.owner || !Wire.isId(id)) {
                throw new Notice("配对信息与这部手机不匹配，请在电脑上重新配对。");
            }
            Wire.Pairing pair = Wire.derive(local, peer.getString("public"), id, auth.owner);
            try {
                synchronized (LOCK) {
                    check(auth);
                    String slot = auth.slot(id);
                    if (vault.has(slot)) throw new Notice("本机已有配对记录，请重新启动连接器。");
                    vault.put(slot, pair.keys);
                }
                checkCode = pair.code;
            } finally { Arrays.fill(pair.keys, (byte) 0); }
        } catch (Notice known) { throw known; }
        catch (Exception ignored) { throw new Notice("无法验证电脑身份，请重新配对。"); }
        onStatus.accept("请在自己的电脑输入核对码 " + checkCode + "，确认连接。");
        long deadline = System.nanoTime() + TimeUnit.SECONDS.toNanos(121);
        while (System.nanoTime() < deadline) {
            try { Thread.sleep(1500); }
            catch (InterruptedException interrupted) {
                Thread.currentThread().interrupt();
                throw new Notice("配对已中断，请刷新设备列表。");
            }
            JSONArray devices = devices(auth);
            for (int i = 0; i < devices.length(); i++) {
                JSONObject device = devices.getJSONObject(i);
                if (id.equals(device.optString("id"))) return device;
            }
        }
        throw new Notice("等待确认超时，请检查电脑并刷新设备列表。");
    }

    public void forget(String id) throws Exception {
        Auth auth;
        synchronized (LOCK) {
            if (demoData != null) { demoData.forget(id); return; }
            auth = authorization();
        }
        if (!Wire.isId(id)) throw new Notice("设备信息无效。");
        try { request(auth, "forget", value("id", id)); }
        catch (Notice error) { if (error.status != 404) throw error; }
        synchronized (LOCK) {
            check(auth);
            transports.remove(id);
            vault.remove(auth.slot(id));
        }
    }

    static final class Attachment {
        static final int LIMIT = 10 * 1024 * 1024;
        private static final int CHUNK = 30 * 1024;
        final String name;
        final byte[] bytes;

        Attachment(String name, byte[] bytes) throws Notice {
            if (name == null || name.trim().isEmpty() || name.equals(".") || name.equals("..")
                    || name.getBytes(StandardCharsets.UTF_8).length > 180
                    || name.matches("(?s).*[\\p{Cc}\\p{Cf}\\p{Zl}\\p{Zp}/\\\\:].*")) {
                throw new Notice("文件名过长或含特殊字符，请重命名后再选。");
            }
            if (bytes.length == 0 || bytes.length > LIMIT) throw new Notice("请选择非空文件，最大 10 MB。");
            this.name = name;
            this.bytes = bytes;
        }
    }

    // Lock the whole upload and the final send to the same paired device session.
    // Each chunk uses the ordinary authenticated and encrypted request path.
    JSONObject sendAttachment(String id, String session, JSONObject message, Attachment file,
                              IntConsumer progress, AtomicBoolean cancelled) throws Exception {
        Auth auth;
        synchronized (LOCK) {
            if (demoData != null) throw new Notice("请先连接自己的电脑再发送附件。");
            auth = authorization();
        }
        String op = message.optString("op");
        if (!"create".equals(op) && !"send".equals(op)) throw new Notice("当前操作无法发送附件。");
        String upload = Wire.randomHex(16);
        String digest = Wire.hex(MessageDigest.getInstance("SHA-256").digest(file.bytes));
        boolean submitted = false;
        try {
            for (int i = 0; i < file.bytes.length; i += Attachment.CHUNK) {
                ensureUploading(cancelled);
                int end = Math.min(file.bytes.length, i + Attachment.CHUNK);
                String data = Base64.getEncoder().encodeToString(Arrays.copyOfRange(file.bytes, i, end));
                JSONObject chunk = value("op", "upload").put("upload", upload)
                        .put("name", file.name).put("size", file.bytes.length).put("sha256", digest)
                        .put("offset", i).put("data", data);
                JSONObject reply = call(id, chunk, auth, session);
                if (reply.optLong("received") != end) throw new Notice("附件传输未完成，请重新发送。");
                progress.accept((int) ((long) end * 100 / file.bytes.length));
            }
            ensureUploading(cancelled);
            JSONObject send = new JSONObject(message.toString()).put("attachment", upload);
            submitted = true;
            return call(id, send, auth, session);
        } catch (Exception error) {
            if (!submitted) {
                // Never discard an attachment that may already belong to a turn.
                try { call(id, value("op", "cancelUpload").put("upload", upload), auth, session); }
                catch (Exception ignored) { }
                String detail = error.getMessage() == null ? "" : error.getMessage();
                if (detail.contains("不支持") || detail.contains("请求格式") || detail.contains("请求无效")) {
                    throw new Notice("请将电脑连接器更新到 1.4.0 或更高版本后发送文件。");
                }
                throw new Notice(detail.isEmpty() ? "附件传输中断，消息尚未发送。" : detail);
            }
            throw error;
        }
    }

    private static void ensureUploading(AtomicBoolean cancelled) throws Notice {
        if (cancelled.get() || Thread.currentThread().isInterrupted()) throw new Notice("已取消上传。");
    }

    public JSONObject call(String id, JSONObject body) throws Exception {
        return call(id, body, null, null);
    }

    private JSONObject call(String id, JSONObject body, Auth pinned, String expected) throws Exception {
        Auth auth;
        String session;
        synchronized (LOCK) {
            if (pinned != null) {
                check(pinned);
                if (expected == null || !expected.equals(transports.get(id))) {
                    throw new Notice("电脑连接已变化，请确认设备再发送。");
                }
            }
            if (demoData != null) return demoData.call(id, body);
            auth = authorization();
            session = transports.get(id);
        }
        if (!Wire.isId(id)) throw new Notice("设备信息无效。");
        if (session == null) {
            devices(auth);
            synchronized (LOCK) {
                check(auth);
                session = transports.get(id);
            }
        }
        if (session == null) throw new Notice("电脑离线，请先打开连接器。");
        // Android escapes '/' by default. Base64 with many slashes must still fit the frame.
        byte[] plain = "upload".equals(body.optString("op"))
                ? body.toString().replace("\\/", "/").getBytes(StandardCharsets.UTF_8) : encode(body);
        if (plain.length > 47000) throw new Notice("消息过长，请分段发送。");
        byte[] keys = null;
        try {
            synchronized (LOCK) {
                check(auth);
                String slot = auth.slot(id);
                if (!vault.has(slot)) throw new Notice("请先在这部手机上配对电脑。");
                keys = vault.get(slot);
            }
            String rid = Wire.randomHex(16);
            long at = now();
            String box = Wire.seal(keys, id, session, rid, at, plain);
            JSONObject envelope = value("type", "request").put("id", id).put("session", session)
                    .put("rid", rid).put("at", at).put("box", box);
            JSONObject response = object(request(auth, "call", envelope));
            if (!"response".equals(response.optString("type")) ||
                    !id.equals(response.optString("id")) || !session.equals(response.optString("session")) ||
                    !rid.equals(response.optString("rid")) || at != response.optLong("at")) {
                throw new Notice("收到的回复与请求不匹配，请刷新会话。");
            }
            byte[] decoded = Wire.open(keys, id, session, rid, at, response.getString("box"));
            JSONObject reply;
            try { reply = object(new String(decoded, StandardCharsets.UTF_8)); }
            finally { Arrays.fill(decoded, (byte) 0); }
            synchronized (LOCK) { check(auth); }
            if (!reply.optString("error", "").isEmpty()) throw new Notice(reply.getString("error"));
            if ("read".equals(body.optString("op")) &&
                    !body.getString("thread").equals(reply.getJSONObject("thread").optString("id"))) {
                throw new Notice("电脑返回了其他会话，请刷新。");
            }
            return reply;
        } catch (Notice known) { throw known; }
        catch (Exception ignored) { throw new Notice("无法验证电脑返回的消息，请刷新并核对会话。"); }
        finally {
            Arrays.fill(plain, (byte) 0);
            if (keys != null) Arrays.fill(keys, (byte) 0);
        }
    }
}
