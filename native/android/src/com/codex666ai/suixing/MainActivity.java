package com.codex666ai.suixing;

import android.app.Activity;
import android.app.AlertDialog;
import android.content.Intent;
import android.content.res.Configuration;
import android.graphics.Color;
import android.graphics.Typeface;
import android.os.Build;
import android.os.Bundle;
import android.os.Handler;
import android.os.Looper;
import android.view.Gravity;
import android.view.View;
import android.view.Window;
import android.view.WindowInsets;
import android.view.WindowManager;
import android.view.inputmethod.InputMethodManager;
import android.widget.FrameLayout;
import android.widget.LinearLayout;
import android.widget.ProgressBar;
import android.widget.TextView;
import android.widget.Toast;
import org.json.JSONArray;
import org.json.JSONException;
import org.json.JSONObject;
import java.util.HashMap;
import java.util.Map;
import java.util.concurrent.Callable;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import java.util.concurrent.Future;
import java.util.function.Consumer;

import static com.codex666ai.suixing.Ui.FULL;

/** Native navigation, device management and service selection. */
public final class MainActivity extends Activity {
    final Handler main = new Handler(Looper.getMainLooper());
    private final ExecutorService workers = Executors.newFixedThreadPool(3);
    private final ExecutorService services = Executors.newSingleThreadExecutor();
    Ui ui;
    MobileClient client;
    LinearLayout page;
    private FrameLayout frame;
    AlertDialog dialog;
    UiUpdates updates;
    private Runnable back, onReturn;
    JSONArray machines = new JSONArray();
    JSONObject device;
    boolean demo;
    private boolean resumed;
    private volatile int epoch;
    private String selected = "";
    private boolean syncing;
    private Runnable connectionChanged;
    private Runnable whenOnline;
    boolean linkOK = true;
    private boolean busy;
    private Future<?> pairingWait;
    private String pendingConnection;
    private static final int SCAN_COMPUTER = 41;
    private static final int PICK_ATTACHMENT = 42;
    private Consumer<android.net.Uri> picked;
    private int pickPage;
    private int scanPage;
    private Consumer<String> scanned;
    private final Map<String, String> drafts = new HashMap<>();
    final Map<String, String> warnings = new HashMap<>();
    String query = "";
    boolean archived;

    @Override public void onCreate(Bundle saved) {
        super.onCreate(saved);
        ui = new Ui(this);
        updates = new UiUpdates(this);
        Window window = getWindow();
        if (Build.VERSION.SDK_INT >= 33) setRecentsScreenshotEnabled(false);
        window.setStatusBarColor(Color.TRANSPARENT);
        window.setNavigationBarColor(Color.TRANSPARENT);
        window.setSoftInputMode(WindowManager.LayoutParams.SOFT_INPUT_ADJUST_RESIZE);
        window.getDecorView().setSystemUiVisibility(
                View.SYSTEM_UI_FLAG_LAYOUT_STABLE | View.SYSTEM_UI_FLAG_LAYOUT_FULLSCREEN |
                View.SYSTEM_UI_FLAG_LAYOUT_HIDE_NAVIGATION |
                (ui.night ? 0 : View.SYSTEM_UI_FLAG_LIGHT_STATUS_BAR | View.SYSTEM_UI_FLAG_LIGHT_NAVIGATION_BAR));
        if (Build.VERSION.SDK_INT >= 30) window.setDecorFitsSystemWindows(false);
        if (Build.VERSION.SDK_INT >= 29) window.setNavigationBarContrastEnforced(false);
        frame = new FrameLayout(this);
        // Keep conversations and one-time pairing details out of system state.
        frame.setSaveFromParentEnabled(false);
        frame.setImportantForAutofill(View.IMPORTANT_FOR_AUTOFILL_NO_EXCLUDE_DESCENDANTS);
        if (Build.VERSION.SDK_INT >= 29) {
            frame.setImportantForContentCapture(View.IMPORTANT_FOR_CONTENT_CAPTURE_NO_EXCLUDE_DESCENDANTS);
        }
        frame.setBackgroundColor(ui.paper);
        frame.setOnApplyWindowInsetsListener((v, insets) -> {
            if (Build.VERSION.SDK_INT >= 30) {
                android.graphics.Insets bounds = insets.getInsets(WindowInsets.Type.systemBars()
                        | WindowInsets.Type.displayCutout() | WindowInsets.Type.ime());
                v.setPadding(bounds.left, bounds.top, bounds.right, bounds.bottom);
            } else {
                v.setPadding(insets.getSystemWindowInsetLeft(), insets.getSystemWindowInsetTop(),
                        insets.getSystemWindowInsetRight(), insets.getSystemWindowInsetBottom());
            }
            return insets;
        });
        setContentView(frame);
        frame.requestApplyInsets();
        if (saved == null) readLink(getIntent());
        restore();
    }

    private void readLink(Intent input) {
        if (!Intent.ACTION_VIEW.equals(input.getAction())) return;
        String raw = input.getDataString();
        input.setData(null);
        pendingConnection = PairLink.decode(raw);
    }

    @Override protected void onNewIntent(Intent input) {
        super.onNewIntent(input);
        if (!Intent.ACTION_VIEW.equals(input.getAction())) return;
        if (client == null || busy || dialog != null && dialog.isShowing()) {
            Toast.makeText(this, "请先完成当前操作，再扫码连接", Toast.LENGTH_SHORT).show();
            return;
        }
        readLink(input);
        if (pendingConnection == null) {
            Toast.makeText(this, "随行配对链接无效，请重新扫码", Toast.LENGTH_SHORT).show();
            return;
        }
        // Keep the current screen and drafts intact unless the user explicitly
        // chooses to leave it. The confirmation never contacts the new host.
        String incoming = pendingConnection;
        pendingConnection = null;
        main.post(() -> {
            if (!isFinishing() && !isDestroyed() && !busy) {
                dialog = new AlertDialog.Builder(this).setTitle("打开电脑配对页？")
                        .setMessage("请核对电脑显示的地址\n\n" + origin(incoming))
                        .setPositiveButton("查看配对信息", (d,i) -> showPairLink(incoming))
                        .setNegativeButton("取消", null).show();
            }
        });
    }

    private void showPairLink(String incoming) {
        if (demo) {
            Toast.makeText(this, "请先退出离线体验，再扫码连接", Toast.LENGTH_LONG).show();
            return;
        }
        new UiPairing(this).open(this::checkComputers, incoming);
    }

    void scan(Consumer<String> next) {
        if (busy || demo || !foreground() || scanned != null) return;
        closeKeyboard();
        scanPage = epoch;
        scanned = next;
        startActivityForResult(new Intent(this, ScanActivity.class), SCAN_COMPUTER);
    }

    void pickFile(Consumer<android.net.Uri> onPick) {
        if (busy || demo || !foreground() || picked != null) return;
        closeKeyboard();
        picked = onPick;
        pickPage = epoch;
        Intent intent = new Intent(Intent.ACTION_OPEN_DOCUMENT).addCategory(Intent.CATEGORY_OPENABLE)
                .setType("*/*").addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION);
        try {
            startActivityForResult(intent, PICK_ATTACHMENT);
        } catch (RuntimeException error) {
            picked = null;
            toast("无法打开文件选择器");
        }
    }

    @Override protected void onActivityResult(int request, int result, Intent data) {
        super.onActivityResult(request, result, data);
        if (request == PICK_ATTACHMENT) {
            Consumer<android.net.Uri> next = picked;
            picked = null;
            if (next != null && current(pickPage) && !busy && !demo && result == RESULT_OK && data != null
                    && data.getData() != null && "content".equals(data.getData().getScheme())) {
                next.accept(data.getData());
            }
            return;
        }
        if (request != SCAN_COMPUTER) return;
        Consumer<String> next = scanned;
        scanned = null;
        if (next == null || !current(scanPage) || busy || demo) return;
        if (result == ScanActivity.MANUAL) {
            next.accept(null);
        } else if (result == RESULT_OK && data != null) {
            String address = PairLink.scanned(data.getStringExtra(ScanActivity.CONNECTION));
            if (address != null) next.accept(address);
        }
    }

    private void restore() {
        loading("正在读取连接…");
        dispatch(services, () -> new MobileClient(getApplicationContext()), restored -> {
            client = restored;
            if (pendingConnection != null) {
                String incoming = pendingConnection;
                pendingConnection = null;
                showPairLink(incoming);
            } else if (client.signedIn()) loadProfile();
            else welcome();
        }, reason -> issue(reason, this::restore));
    }

    @Override public void onConfigurationChanged(Configuration config) {
        super.onConfigurationChanged(config);
        if (page == null) return;
        FrameLayout.LayoutParams params = (FrameLayout.LayoutParams)page.getLayoutParams();
        params.width = config.screenWidthDp >= 720 ? ui.dp(700) : FULL;
        page.setLayoutParams(params);
        frame.requestApplyInsets();
    }

    @Override protected void onResume() {
        super.onResume();
        resumed = true;
        updates.resume();
        if (onReturn != null) onReturn.run();
    }

    @Override protected void onPause() {
        resumed = false;
        super.onPause();
    }

    @Override protected void onDestroy() {
        ++epoch;
        updates.close();
        if (dialog != null) dialog.dismiss();
        main.removeCallbacksAndMessages(null);
        workers.shutdownNow();
        services.shutdownNow();
        super.onDestroy();
    }

    @Override public void onBackPressed() {
        if (busy) {
            toast("操作正在提交，请稍候");
            return;
        }
        if (back != null) back.run();
        else super.onBackPressed();
    }

    boolean foreground() { return resumed && !isFinishing() && !isDestroyed(); }
    int generation() { return epoch; }
    boolean current(int expected) { return expected == epoch && !isFinishing() && !isDestroyed(); }
    void onReturn(Runnable refresh) { onReturn = refresh; }

    void closeKeyboard() {
        ((InputMethodManager)getSystemService(INPUT_METHOD_SERVICE))
                .hideSoftInputFromWindow(frame.getWindowToken(), 0);
    }

    void startPage(Runnable previous) {
        ++epoch;
        updates.detach();
        if (pairingWait != null) {
            pairingWait.cancel(true);
            pairingWait = null;
        }
        main.removeCallbacksAndMessages(null);
        if (dialog != null) dialog.dismiss();
        dialog = null;
        closeKeyboard();
        busy = false;
        syncing = false;
        onReturn = null;
        connectionChanged = null;
        whenOnline = null;
        back = previous;
        frame.removeAllViews();
        page = ui.col();
        page.setFocusableInTouchMode(true);
        page.requestFocus();
        FrameLayout.LayoutParams size = new FrameLayout.LayoutParams(FULL, FULL, Gravity.CENTER_HORIZONTAL);
        if (getResources().getConfiguration().screenWidthDp >= 720) size.width = ui.dp(700);
        frame.addView(page, size);
        if (demo) {
            TextView notice = ui.centered(ui.text("本地演示  ·  不连接真实电脑", 13, ui.green, true));
            notice.setBackgroundColor(ui.tint);
            ui.add(page, ui.pad(notice, 10, 6));
        }
    }

    void lockActions(boolean value) { busy = value; }
    boolean locked() { return busy; }

    LinearLayout body() {
        LinearLayout body = ui.pad(ui.col(), 22, 18);
        ui.grow(page, ui.scroll(body));
        return body;
    }

    void toast(String msg) {
        if (foreground()) Toast.makeText(this, msg, Toast.LENGTH_SHORT).show();
    }

    static JSONObject obj(Object... pairs) {
        JSONObject result = new JSONObject();
        try {
            for (int i = 0; i < pairs.length; i += 2) {
                result.put((String)pairs[i], pairs[i+1]);
            }
        } catch (JSONException e) {
            throw new IllegalArgumentException("请求格式不正确", e);
        }
        return result;
    }

    static String name(JSONObject device) {
        String s = device.optString("name").trim();
        return s.isEmpty() ? "我的电脑" : s;
    }

    static String title(JSONObject thread) {
        String s = thread.optString("title").trim();
        return s.isEmpty() ? "未命名会话" : s;
    }

    static JSONObject find(JSONArray objects, String id) {
        for (int i=0; i<objects.length(); ++i) {
            JSONObject candidate = objects.optJSONObject(i);
            if (candidate != null && id.equals(candidate.optString("id"))) return candidate;
        }
        return null;
    }

    static boolean paired(JSONObject pc) { return pc != null && pc.optBoolean("paired"); }
    static boolean online(JSONObject pc) { return paired(pc) && pc.optBoolean("online"); }

    // Every asynchronous response is bound to the screen that requested it.
    // Mutation results are never automatically retried after transport failures.
    <T> void run(Callable<T> job, Consumer<T> done, Consumer<String> fail) {
        dispatch(workers, job, done, fail);
    }

    private <T> Future<?> dispatch(ExecutorService executor, Callable<T> job,
                                   Consumer<T> done, Consumer<String> fail) {
        int screen = epoch;
        return executor.submit(() -> {
            if (screen != epoch) return;
            try {
                T result = job.call();
                main.post(() -> { if (current(screen)) done.accept(result); });
            } catch (Exception error) {
                String message = error.getMessage();
                main.post(() -> {
                    if (!current(screen)) return;
                    fail.accept(message == null || message.isEmpty() ?
                            "网络连接中断，请稍后重试" : message);
                });
            }
        });
    }

    void rpc(JSONObject request, Consumer<JSONObject> done, Consumer<String> fail) {
        rpc(request, null, done, fail);
    }

    void rpc(JSONObject request, UiAttachment attachment, Consumer<JSONObject> done, Consumer<String> fail) {
        if (!online(device) || !linkOK) {
            fail.accept("电脑已离线，请重新连接");
            return;
        }
        String id = device.optString("id");
        String session = device.optString("session");
        Callable<JSONObject> work = attachment != null && attachment.hasFile()
                ? attachment.prepare(id, session, request)
                : () -> client.call(id, request);
        run(work, response -> {
            if (device == null || !id.equals(device.optString("id"))) return;
            JSONObject t = response == null ? null : response.optJSONObject("thread");
            boolean create = "create".equals(request.optString("op"));
            if (response == null) fail.accept("没有收到电脑回复，请刷新");
            else if (!response.optString("error").isEmpty()) fail.accept(response.optString("error"));
            else if (create && (t == null || !(t.opt("id") instanceof String)
                    || t.optString("id").trim().isEmpty() || t.optBoolean("archived"))) {
                fail.accept("未能确认新会话，请刷新会话列表");
            } else if (!create && t != null && !t.optString("id").equals(request.optString("thread"))) {
                fail.accept("收到的会话不匹配，请刷新");
            }
            else done.accept(response);
        }, fail);
    }

    void later(long delay, Runnable work) {
        int screen = epoch;
        main.postDelayed(() -> { if (current(screen) && foreground()) work.run(); }, delay);
    }

    private void clearIdentity() {
        device = null;
        selected = "";
        machines = new JSONArray();
        warnings.clear();
        drafts.clear();
        demo = false;
        linkOK = true;
        query = "";
        archived = false;
    }

    String draft(String key) { return drafts.getOrDefault(key, ""); }
    void saveDraft(String key, String text) {
        if (text.isEmpty()) drafts.remove(key);
        else drafts.put(key, text);
    }

    private void discard(String id) {
        drafts.keySet().removeIf(k -> k.startsWith(id + "/"));
        warnings.keySet().removeIf(k -> k.startsWith(id + "/"));
    }

    private void loading(String message) {
        startPage(null);
        busy = true;
        LinearLayout center = body();
        center.setGravity(Gravity.CENTER);
        center.addView(new ProgressBar(this), ui.dp(34), ui.dp(34));
        ui.gap(center, 16);
        ui.add(center, ui.centered(ui.small(message)));
    }

    void alert(String title, String content, String label, Runnable action) {
        if (!foreground()) return;
        if (dialog != null) dialog.dismiss();
        dialog = new AlertDialog.Builder(this).setTitle(title).setMessage(content)
                .setPositiveButton(label, (d, i) -> action.run())
                .setNegativeButton("取消", null).show();
    }

    void show(String title, LinearLayout content) {
        if (!foreground()) return;
        if (dialog != null) dialog.dismiss();
        content.setBackgroundColor(ui.paper);
        dialog = new AlertDialog.Builder(this).setTitle(title).setView(ui.scroll(content))
                .setNegativeButton("关闭", null).show();
    }

    void dismiss() { if (dialog != null) dialog.dismiss(); }

    private void welcome() {
        startPage(null);
        ui.add(page, ui.brand());
        LinearLayout center = body();
        center.setGravity(Gravity.CENTER);
        ui.add(center, ui.icon("hero", ui.green, 164));
        ui.gap(center, 16);
        ui.add(center, ui.centered(ui.text("随时接着聊", 30, ui.ink, true)));
        ui.gap(center, 12);
        ui.add(center, ui.centered(ui.small("在手机上继续电脑里的 Codex 对话，\n查看任务进度，确认重要操作。")));
        ui.gap(center, 26);
        ui.add(center, ui.primary("扫一扫连接电脑", () ->
                scan(value -> new UiPairing(this).open(this::welcome, value))));
        ui.gap(center, 12);
        ui.add(center, ui.ghost("手动连接电脑", () -> pairing(this::welcome)));
        ui.gap(center, 6);
        ui.add(center, ui.link("离线体验", ui.green, () -> {
            loading("正在打开示例会话…");
            dispatch(services, () -> {
                client.demo();
                return client.account();
            }, this::openProfile, reason -> issue(reason, this::home));
        }));
        if (!client.savedSites().isEmpty()) {
            ui.add(center, ui.link("已保存的服务", ui.green, () -> savedServices(this::welcome)));
        }
        updates.attach(center, false);
    }

    private void issue(String reason, Runnable retry) {
        startPage(client == null ? null : this::home);
        LinearLayout center = body();
        center.setGravity(Gravity.CENTER);
        ui.add(center, ui.centered(ui.text("暂时无法连接", 24, ui.ink, true)));
        if (client != null && !client.site().isEmpty()) {
            ui.gap(center, 10);
            ui.add(center, ui.centered(ui.small(origin(client.site()))));
        }
        ui.gap(center, 14);
        ui.add(center, ui.centered(ui.small(reason)));
        ui.gap(center, 24);
        ui.add(center, ui.primary("重新连接", retry));
        updates.attach(center, false);
        if (client == null) return;
        if (!demo) {
            ui.gap(center, 10);
            ui.add(center, ui.ghost("扫一扫连接电脑", () ->
                    scan(value -> new UiPairing(this).open(this::home, value))));
        }
        ui.gap(center, 10);
        ui.add(center, ui.ghost("已保存的服务", () -> savedServices(() -> issue(reason, retry))));
        ui.add(center, ui.link("返回首页", ui.green, this::home));
    }

    private void loadProfile() {
        loading("正在读取连接…");
        dispatch(services, client::account, this::openProfile, reason -> issue(reason, this::loadProfile));
    }

    private void openProfile(JSONObject profile) {
        if (profile == null) {
            clearIdentity();
            welcome();
            return;
        }
        demo = profile.optBoolean("demo");
        loadDevices();
    }

    void home() {
        if (busy) return;
        clearIdentity();
        loading("正在返回首页…");
        dispatch(services, () -> {
            client.logout();
            return true;
        }, ok -> welcome(), reason -> issue(reason, this::home));
    }

    static String origin(String site) {
        int hash = site.indexOf('#');
        return hash < 0 ? site : site.substring(0, hash);
    }

    private void serviceInfo(LinearLayout box, String site) {
        ui.add(box, ui.text(origin(site), 16, ui.ink, true));
        int pin = site.indexOf("#sha256=");
        if (pin < 0) return;
        ui.gap(box, 6);
        String fingerprint = site.substring(pin + 8);
        TextView digest = ui.add(box, ui.text("SHA-256 · " + fingerprint.replaceAll("(.{8})(?!$)", "$1 "),
                12, ui.muted, false));
        digest.setTypeface(Typeface.MONOSPACE);
    }

    private void savedServices(Runnable previous) {
        if (busy) return;
        startPage(previous);
        ui.add(page, ui.heading("已保存的服务", this::onBackPressed));
        LinearLayout content = body();
        ui.add(content, ui.small("选择服务，查看在这部手机上与它配对的电脑。"));
        ui.gap(content, 18);
        java.util.List<String> sites = client.savedSites();
        if (sites.isEmpty()) ui.add(content, ui.small("还没有保存的服务。"));
        for (String site : sites) {
            LinearLayout row = ui.add(content, ui.pad(ui.row(), 8, 8));
            row.setBackground(ui.shape(ui.surface, 18, true));
            LinearLayout details = ui.grow(row, ui.pad(ui.col(), 8, 8));
            if (site.equals(client.site())) {
                ui.add(details, ui.text("当前服务", 13, ui.green, true));
                ui.gap(details, 5);
            }
            serviceInfo(details, site);
            ui.click(details, Color.TRANSPARENT, 14, false, () -> selectService(site));
            ui.add(row, ui.link("移除", ui.red, () -> removeService(site, previous)));
            ui.gap(content, 12);
        }
        ui.gap(content, 10);
        ui.add(content, ui.primary("连接电脑", () -> pairing(() -> savedServices(previous))));
    }

    private void selectService(String site) {
        if (busy) return;
        clearIdentity();
        loading("正在切换服务…");
        dispatch(services, () -> {
            client.setSite(site);
            return client.account();
        }, this::openProfile, reason -> issue(reason, () -> selectService(site)));
    }

    private void removeService(String site, Runnable previous) {
        boolean active = site.equals(client.site());
        alert("移除已保存的服务？", site + "\n\n建议先在「我的电脑」中解绑。移除只会删除这部手机上该服务的记录和所有配对密钥，电脑端仍会保留配对。再次连接需要重新配对。",
                "仅从本机移除", () -> {
                    loading("正在移除服务…");
                    dispatch(services, () -> {
                        client.removeSite(site);
                        return true;
                    }, ok -> {
                        if (active) {
                            clearIdentity();
                            welcome();
                        } else {
                            busy = false;
                            savedServices(previous);
                        }
                    }, reason -> {
                        busy = false;
                        savedServices(previous);
                        toast(reason);
                    });
                });
    }

    private void loadDevices() {
        loading("正在连接电脑…");
        run(client::devices, devices -> {
            busy = false;
            machines = devices;
            JSONObject best = find(machines, selected);
            if (!paired(best)) {
                for (int i=0; i<machines.length(); ++i) {
                    JSONObject pc = machines.optJSONObject(i);
                    if (online(pc)) { best = pc; break; }
                    if (!paired(best) && paired(pc)) best = pc;
                }
            }
            select(best);
        }, reason -> issue(reason, this::loadDevices));
    }

    private void select(JSONObject pc) {
        device = pc;
        selected = pc == null ? "" : pc.optString("id");
        query = "";
        archived = false;
        linkOK = true;
        if (paired(device)) inbox();
        else computers();
    }

    void inbox() {
        new UiInbox(this).open();
    }

    /** Revalidate pairing on resume before running further requests. */
    void watchDevices(Runnable updated, Runnable refresh) {
        connectionChanged = updated;
        whenOnline = refresh;
        onReturn(() -> resync(true));
        scheduleSync();
    }

    private int syncToken;
    private void scheduleSync() {
        int token = ++syncToken;
        later(12000, () -> { if (token == syncToken) resync(false); });
    }

    void resync(boolean force) {
        if (syncing || !foreground()) return;
        if (busy) { scheduleSync(); return; }
        syncing = true;
        run(client::devices, list -> {
            syncing = false;
            if (busy) { scheduleSync(); return; }
            boolean previous = linkOK && online(device);
            machines = list;
            JSONObject updated = find(list, selected);
            if (!paired(updated)) {
                discard(selected);
                select(null);
                toast("配对状态已变化，请重新连接电脑");
                return;
            }
            device = updated;
            linkOK = true;
            connectionChanged.run();
            if (online(device) && (!previous || force)) whenOnline.run();
            scheduleSync();
        }, error -> {
            syncing = false;
            linkOK = false;
            connectionChanged.run();
            scheduleSync();
        });
    }

    void computers() {
        if (busy) return;
        startPage(paired(device) ? this::inbox : this::home);
        LinearLayout header = ui.heading("我的电脑", this::onBackPressed);
        ui.add(header, ui.iconButton("refresh", "刷新设备", this::loadDevices));
        ui.add(page, header);
        LinearLayout content = body();
        if (!demo) {
            ui.add(content, ui.small("当前服务"));
            ui.gap(content, 6);
            serviceInfo(content, client.site());
            ui.gap(content, 24);
        }
        ui.add(content, ui.small("已连接的电脑"));
        ui.gap(content, 8);
        if (machines.length() == 0) ui.add(content, ui.small("还没有配对电脑。"));
        for (int i=0; i<machines.length(); ++i) {
            JSONObject pc = machines.optJSONObject(i);
            if (pc == null) continue;
            LinearLayout card = ui.add(content, ui.pad(ui.row(), 8, 10));
            card.setBackground(ui.shape(ui.surface, 18, true));
            LinearLayout choose = ui.grow(card, ui.pad(ui.row(), 6, 5));
            ui.add(choose, ui.icon("desktop", ui.green, 32));
            ui.gap(choose, 10);
            LinearLayout desc = ui.grow(choose, ui.col());
            ui.add(desc, ui.text(name(pc), 16, ui.ink, true));
            ui.gap(desc, 3);
            String state = !paired(pc) ? "本机待配对" : online(pc) ? "在线" : "离线";
            ui.add(desc, ui.text(pc.optString("os") + " · " + state, 13,
                    online(pc) ? ui.green : ui.muted, false));
            ui.click(choose, Color.TRANSPARENT, 14, false, () -> {
                if (!paired(pc)) pairing(this::computers); else select(pc);
            });
            if (!demo) ui.add(card, ui.link("解绑", ui.red, () -> forget(pc)));
            ui.gap(content, 10);
        }
        ui.gap(content, 10);
        if (!demo) {
            ui.add(content, ui.primary("连接新电脑", () -> pairing(this::computers)));
            ui.gap(content, 10);
            ui.add(content, ui.ghost("已保存的服务", () -> savedServices(this::computers)));
            ui.gap(content, 10);
        }
        ui.add(content, ui.link(demo ? "退出演示" : "返回首页", ui.green, this::home));
        if (!demo) updates.attach(content, false);
    }

    private void forget(JSONObject pc) {
        String id = pc.optString("id");
        alert("解绑电脑", "确认解绑「" + name(pc) + "」？电脑中的历史会话会保留，重新连接时需要配对。", "解绑", () -> {
            loading("正在解绑…");
            run(() -> { client.forget(id); return true; }, ok -> {
                discard(id);
                toast("已解绑电脑");
                // The last direct computer shuts down its HTTPS listener on
                // revocation. Asking it for another list would show an error.
                if (machines.length() == 1 && find(machines, id) != null) {
                    busy = false;
                    home();
                } else {
                    loadDevices();
                }
            }, reason -> issue(reason, this::loadDevices));
        });
    }

    private void pairing(Runnable previous) {
        if (!busy) new UiPairing(this).open(previous);
    }

    // The one-time code is used only by this attempt. Only the canonical address
    // crosses the boundary into service storage.
    void connect(String site, String code, Consumer<String> status, Consumer<String> fail) {
        clearIdentity();
        dispatch(services, () -> client.setSite(site), ignored ->
                pairingWait = dispatch(workers, () -> client.pair(code, status), result -> {
                    selected = result.optString("id");
                    toast("已配对 " + name(result));
                    loadDevices();
                }, fail), fail);
    }

    void checkComputers() {
        if (client.signedIn()) loadProfile();
        else welcome();
    }

}
