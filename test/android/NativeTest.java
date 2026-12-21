package com.codex666ai.suixing;

import java.io.BufferedReader;
import java.io.InputStreamReader;
import java.nio.charset.StandardCharsets;
import java.util.Base64;
import java.util.regex.Matcher;
import java.util.regex.Pattern;
import org.json.JSONArray;
import org.json.JSONObject;

public final class NativeTest {
    private static void require(boolean ok, String description) {
        if (!ok) throw new AssertionError(description);
    }

    private static String qr(String plain) {
        return "suixing://pair/" + Base64.getUrlEncoder().withoutPadding()
                .encodeToString(plain.getBytes(StandardCharsets.UTF_8));
    }

    private static void addresses() throws Exception {
        String address = "  HTTPS://Example.org:443/#code=012345678901  ";
        require("https://example.org".equals(MobileClient.parseSite(address)), "normalize HTTPS origin");
        require("012345678901".equals(MobileClient.parseCode(address)), "extract temporary code");
        String pin = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef";
        String direct = "https://192.168.1.23:443#sha256=" + pin + "&code=012345678901";
        String relay = "https://relay.example.org#code=012345678901";
        require(direct.equals(PairLink.decode(qr(direct))), "direct QR preserves explicit port and pin");
        require(relay.equals(PairLink.decode(qr(relay))), "relay QR");
        for (String input : new String[] {null, "suixing://pair/", qr(direct) + "=", qr(relay) + "?a=1",
                qr(relay) + "/other", qr("http://example.org#code=012345678901"),
                qr("https://example.org"), qr("https://example.org/#code=012345678901"),
                qr("https://example.org#code=1234"), qr(relay + "&code=012345678901"),
                qr(direct.replace("sha256=", "sha256=Z")), qr(relay + "\n")}) {
            require(PairLink.decode(input) == null, "malformed QR must not prefill an address");
        }
        for (String input : new String[] {"", "example.org", "http://example.org", "https://a:b@example.org",
                "https://example.org?", "https://example.org/path", "https://example.org:0",
                "https://example.org:65536", "https://example.org#", "https://example.org#code=1",
                "https://example.org#sha256=123", "https://example.org#code=012345678901&code=012345678901",
                "https://example.org#code=012345678901&other=x", "https://example.org#code=%30%31"}) {
            try {
                MobileClient.parseSite(input);
                throw new AssertionError("malformed origin accepted");
            } catch (MobileClient.Notice expected) { }
        }
    }

    private static void rejectPeer(MobileClient app, String address) throws Exception {
        app.setSite(address);
        try {
            app.devices();
            throw new AssertionError("untrusted peer accepted");
        } catch (MobileClient.Notice expected) {
            require(expected.getMessage().contains("安全连接"), "TLS rejection");
        }
    }

    private static JSONObject request(String operation, String thread) throws Exception {
        return new JSONObject().put("op", operation).put("thread", thread);
    }

    private static boolean contains(JSONObject history, String role, String text) throws Exception {
        JSONArray lines = history.getJSONArray("messages");
        for (int i = 0; i < lines.length(); i++) {
            JSONObject line = lines.getJSONObject(i);
            if (role.equals(line.optString("role")) && text.equals(line.optString("text"))) return true;
        }
        return false;
    }

    private static JSONObject await(MobileClient app, String device, String thread, String role, String text)
            throws Exception {
        for (int i = 0; i < 40; i++) {
            JSONObject history = app.call(device, request("read", thread));
            require(thread.equals(history.getJSONObject("thread").getString("id")), "thread identity");
            if (contains(history, role, text) && !history.getJSONObject("thread").optBoolean("running")) return history;
            Thread.sleep(200);
        }
        throw new AssertionError("expected message was not persisted in the original thread");
    }

    public static void main(String[] args) throws Exception {
        require(args[0].matches("https://127[.]0[.]0[.]1:[0-9]+"), "loopback only");
        addresses();
        String origin = args[0], site = origin + "#sha256=" + args[1];
        String wrongPin = site.substring(0, site.length() - 1) + (site.endsWith("0") ? "1" : "0");
        String thread = args[2], reply = args[3];
        MobileClient app = new MobileClient(null);
        require(app.site().isEmpty() && !app.signedIn() && app.savedSites().isEmpty(), "no default endpoint");
        app.demo();
        require(app.account().optBoolean("demo") && app.devices().length() == 2, "offline demo");
        app.logout();
        rejectPeer(app, origin);
        long first = app.account().optLong("id");
        rejectPeer(app, wrongPin);
        long second = app.account().optLong("id");
        BufferedReader input = new BufferedReader(new InputStreamReader(System.in, StandardCharsets.UTF_8));
        String code = input.readLine();
        require(code.equals(app.setSite(site + "&code=" + code)), "temporary pairing code");
        long owner = app.account().optLong("id");
        require(owner > 0 && owner != first && owner != second && first != second, "identity per pin");
        require(site.equals(app.site()) && origin.equals(app.account().getString("name")), "canonical identity");
        require(app.savedSites().size() == 3 && app.savedSites().contains(site), "saved service");
        for (String address : app.savedSites()) require(!address.contains("code="), "temporary code not saved");
        require(app.devices().length() == 0, "fresh device registry");
        System.out.println("PASS canonical service addresses, isolated identities, correct and invalid TLS pins");
        JSONObject paired = app.pair(code, status -> {
            Matcher matcher = Pattern.compile("[0-9]{6}").matcher(status);
            require(matcher.find(), "companion check code");
            // The runner consumes this control frame privately, without logging it.
            System.out.println("confirm " + matcher.group());
        });
        require(paired.optBoolean("online") && paired.optBoolean("paired"), "device linked");
        String device = paired.getString("id");
        JSONArray rows = app.call(device, new JSONObject().put("op", "list")).getJSONArray("threads");
        require(rows.length() == 1 && thread.equals(rows.getJSONObject(0).getString("id")), "only seeded thread");
        JSONObject initial = await(app, device, thread, "assistant", "电脑端已就绪，可以接着聊。");
        require(initial.optBoolean("canSend"), "project access");
        System.out.println("PASS device pairing, thread list and encrypted history");
        String message = "安卓端在同一个会话里继续。";
        app.call(device, request("send", thread).put("text", message));
        JSONObject resumed = await(app, device, thread, "assistant", reply);
        require(contains(resumed, "user", message), "phone request preserved");
        System.out.println("PASS original conversation continued with context");
        JSONObject started = app.call(device, request("send", thread).put("text", "等待停止测试"));
        String turn = started.getString("turn");
        JSONObject live = app.call(device, request("read", thread));
        require(!turn.isEmpty() && turn.equals(live.optString("turn")), "turn ownership");
        app.call(device, request("stop", thread).put("turn", turn));
        await(app, device, thread, "error", "本次任务已停止");
        System.out.println("PASS in-flight task interrupted from Android client");
        JSONArray choices = app.call(device, new JSONObject().put("op","projects")).getJSONArray("projects");
        require(choices.length()==1, "only granted project is shown");
        JSONObject choice = choices.getJSONObject(0);
        String firstChat = "这是从手机发出的新聊天";
        JSONObject direct = app.call(device, new JSONObject().put("op","create")
                .put("project","").put("text",firstChat)).getJSONObject("thread");
        String chat = direct.getString("id");
        require(!chat.equals(thread) && direct.getString("project").equals("直接聊天"), "direct chat grouping");
        JSONObject opened = await(app,device,chat,"assistant","电脑端已就绪，可以接着聊。");
        require(contains(opened,"user",firstChat) && opened.optBoolean("canSend"),"first message persisted");
        app.call(device,request("send",chat).put("text","请接着说"));
        await(app,device,chat,"assistant",reply);
        JSONObject scoped = app.call(device,new JSONObject().put("op","create")
                .put("project",choice.getString("id")).put("text","从项目内新建会话")).getJSONObject("thread");
        require(!scoped.getString("id").equals(chat) && !scoped.getString("id").equals(thread)
                && scoped.getString("project").equals(choice.getString("path")), "project folder creation");
        await(app,device,scoped.getString("id"),"assistant","电脑端已就绪，可以接着聊。");
        JSONArray listed = app.call(device,new JSONObject().put("op","list")).getJSONArray("threads");
        require(listed.length()==3,"one new direct and one new project conversation");
        System.out.println("PASS Android direct and project chat creation, follow-up, list and grouping metadata");
        byte[] bytes = new byte[64003];
        java.util.Arrays.fill(bytes, (byte)'a');
        byte[] prefix = "suixing-file-fixture".getBytes(java.nio.charset.StandardCharsets.US_ASCII);
        System.arraycopy(prefix, 0, bytes, 0, prefix.length);
        for (String bad : new String[]{"", "../note.txt", "c:\\note.txt", "x\ry", "a\u202eb"}) {
            try {
                new MobileClient.Attachment(bad, bytes);
                throw new AssertionError("invalid filename accepted");
            } catch (MobileClient.Notice expected) { }
        }
        java.util.List<Integer> progress = new java.util.ArrayList<>();
        app.sendAttachment(device, paired.getString("session"),
                request("send",thread).put("text","attachment-test"),
                new MobileClient.Attachment("note.txt", bytes), progress::add,
                new java.util.concurrent.atomic.AtomicBoolean());
        require(progress.size()==3 && progress.get(2)==100, "verified upload progress");
        await(app,device,thread,"assistant","收到附件内容");
        System.out.println("PASS Android encrypted multichunk file attachment in existing conversation");
        app.logout();
        require(!app.signedIn() && app.savedSites().size() == 3, "return to service selection");
        app.setSite(origin);
        require(app.account().optLong("id") == first, "restored second identity");
        app.removeSite(origin);
        require(!app.signedIn() && app.savedSites().size() == 2, "remove active service");
        app.setSite(origin);
        require(app.account().optLong("id") != first, "removed identity not reused");
        app.setSite(site);
        app.removeSite(origin);
        app.removeSite(wrongPin);
        app = new MobileClient(null);
        require(app.signedIn() && app.account().optLong("id") == owner, "restored initial identity");
        require(app.devices().getJSONObject(0).optBoolean("paired"), "device key restored after switching");
        await(app, device, thread, "assistant", reply);
        app.forget(device);
        require(app.devices().length() == 0, "unlinked");
        app.removeSite(site);
        require(WireVault.empty() && !app.signedIn(), "all local keys removed");
        System.out.println("PASS service switching, key restoration, unpair and local removal");
    }
}
