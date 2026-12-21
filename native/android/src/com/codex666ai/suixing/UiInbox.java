package com.codex666ai.suixing;

import android.graphics.Color;
import android.text.InputType;

import android.view.View;
import android.view.inputmethod.EditorInfo;
import android.widget.EditText;
import android.widget.LinearLayout;
import android.widget.ScrollView;
import android.widget.TextView;
import java.text.SimpleDateFormat;
import java.util.ArrayList;
import java.util.Calendar;
import java.util.Date;
import java.util.HashSet;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.Set;
import org.json.JSONArray;
import org.json.JSONObject;

/** Device-scoped thread browser with debounced search and lazy cursor paging. */
final class UiInbox {
    private final MainActivity a;
    private final Ui ui;
    private LinearLayout rows, badge;
    private ScrollView scroll;
    private TextView deviceName, recent, archive, state, more;
    private String next = "";
    private boolean pending, paging;
    private int request;
    private final Map<String,JSONObject> threads = new LinkedHashMap<>();
    private final Set<String> collapsed = new HashSet<>();

    UiInbox(MainActivity a) {
        this.a = a;
        this.ui = a.ui;
    }

    void open() {
        a.startPage(null);
        LinearLayout mast = ui.brand();
        TextView create = ui.add(mast, ui.primary("新建会话", () -> new UiNewChat(a).open()));
        create.setTextSize(14);
        create.setMinHeight(ui.dp(44));
        ui.pad(create, 13, 8);
        ui.add(mast, ui.iconButton("desktop", "电脑与服务", a::computers));
        ui.add(a.page, mast);
        LinearLayout top = ui.add(a.page, ui.pad(ui.col(), 20, 0));
        if (!a.demo) a.updates.attach(top, true);
        LinearLayout header = ui.add(top, ui.row());
        ui.grow(header, ui.text("会话", 29, ui.ink, true));
        badge = ui.add(header, ui.pad(ui.row(), 10, 6));
        ui.click(badge, ui.surface, 20, true, a::computers);
        deviceName = ui.add(badge, ui.single("", 14, ui.green, true));
        deviceName.setMaxWidth(ui.dp(156));
        ui.gap(badge, 5);
        ui.add(badge, ui.icon("down", ui.ink, 20));
        ui.gap(top, 14);
        LinearLayout search = ui.add(top, ui.pad(ui.row(), 10, 0));
        search.setBackground(ui.shape(ui.soft, 15, false));
        ui.add(search, ui.icon("search", ui.muted, 24));
        EditText filter = ui.grow(search, ui.field("搜索会话", InputType.TYPE_CLASS_TEXT, 128));
        filter.setBackground(null);
        ui.pad(filter, 10, 8);
        filter.setText(a.query);
        filter.setImeOptions(EditorInfo.IME_ACTION_SEARCH | EditorInfo.IME_FLAG_NO_PERSONALIZED_LEARNING);
        UiArt clear = ui.add(search, ui.iconButton("close", "清空搜索", () -> filter.setText("")));
        clear.setVisibility(a.query.isEmpty() ? View.GONE : View.VISIBLE);
        ui.watch(filter, s -> {
            clear.setVisibility(s.isEmpty() ? View.GONE : View.VISIBLE);
            a.query = s;
            reset(350);
        });
        filter.setOnEditorActionListener((v, action, event) -> {
            a.closeKeyboard();
            reset(0);
            return true;
        });
        LinearLayout tabs = ui.add(top, ui.row());
        recent = ui.add(tabs, ui.link("最近", ui.ink, () -> tab(false)));
        ui.gap(tabs, 10);
        archive = ui.add(tabs, ui.link("已归档", ui.ink, () -> tab(true)));
        tabs.addView(new View(a), new LinearLayout.LayoutParams(0, 1, 1f));
        ui.add(tabs, ui.iconButton("refresh", "刷新会话", () -> {
            if (a.linkOK && MainActivity.online(a.device)) reset(0);
            else a.resync(true);
        }));
        ui.divider(a.page);
        LinearLayout content = ui.pad(ui.col(), 20, 10);
        scroll = ui.grow(a.page, ui.scroll(content));
        rows = ui.add(content, ui.col());
        state = ui.add(content, ui.centered(ui.pad(ui.small(""), 5, 22)));
        state.setAccessibilityLiveRegion(View.ACCESSIBILITY_LIVE_REGION_POLITE);
        more = ui.add(content, ui.link("加载更多会话", ui.green, () -> load(true)));
        ui.gap(content, 16);
        sync();
        reset(0);
        a.watchDevices(this::sync, () -> {
            if (!paging || threads.isEmpty()) load(false);
            else {
                state.setVisibility(View.GONE);
                more.setVisibility(next.isEmpty() ? View.GONE : View.VISIBLE);
            }
        });
    }

    private void sync() {
        boolean ready = a.linkOK && MainActivity.online(a.device);
        deviceName.setText("●  " + MainActivity.name(a.device));
        deviceName.setTextColor(ready ? ui.green : ui.muted);
        badge.setContentDescription("切换电脑，" + MainActivity.name(a.device) + (ready ? "在线" : "离线"));
        if (!ready) {
            request++;
            pending = false;
            state.setText(a.linkOK ? "电脑离线，请启动电脑连接器。" : "连接中断，正在重试…");
            state.setVisibility(View.VISIBLE);
            more.setVisibility(View.GONE);
        }
    }

    private void tab(boolean value) {
        if (value == a.archived) return;
        a.archived = value;
        a.closeKeyboard();
        reset(0);
    }

    private void reset(int delay) {
        int seq = ++request;
        pending = paging = false;
        next = "";
        threads.clear();
        rows.removeAllViews();
        more.setVisibility(View.GONE);
        recent.setTextColor(a.archived ? ui.muted : ui.green);
        archive.setTextColor(a.archived ? ui.green : ui.muted);
        recent.setSelected(!a.archived);
        archive.setSelected(a.archived);
        state.setText("正在读取会话…");
        state.setVisibility(View.VISIBLE);
        scroll.scrollTo(0, 0);
        sync();
        if (delay > 0) a.later(delay, () -> { if (seq == request) load(false); });
        else load(false);
    }

    private void load(boolean append) {
        if (pending || (append && next.isEmpty()) || !a.linkOK || !MainActivity.online(a.device)) return;
        pending = true;
        int seq = ++request;
        ui.enable(more, false);
        String cursor = append ? next : "";
        a.rpc(MainActivity.obj("op","list","cursor",cursor,"search",a.query.trim(),"archived",a.archived), response -> {
            if (seq != request) return;
            pending = false;
            paging = append;
            if (!append) threads.clear();
            JSONArray data = response.optJSONArray("threads");
            if (data != null) for (int i = 0; i<data.length(); ++i) {
                JSONObject t = data.optJSONObject(i);
                if (t != null && !t.optString("id").isEmpty()) threads.put(t.optString("id"),t);
            }
            next = response.optString("next");
            if (next.equals(cursor)) next = "";
            render();
            if (!paging) a.later(25000, () -> {
                if (seq == request && scroll.getScrollY() < ui.dp(60)) load(false);
            });
        }, error -> {
            if (seq != request) return;
            pending = false;
            state.setVisibility(View.VISIBLE);
            state.setText(error);
            ui.enable(more, true);
            a.later(7500, () -> { if (seq == request) a.resync(true); });
        });
    }

    private void render() {
        rows.removeAllViews();
        state.setVisibility(threads.isEmpty() ? View.VISIBLE : View.GONE);
        state.setText(!a.query.trim().isEmpty() ? "没有找到匹配的会话。" :
                a.archived ? "还没有归档会话。" : "还没有会话，点「新建会话」开始聊天。");
        more.setVisibility(next.isEmpty() ? View.GONE : View.VISIBLE);
        ui.enable(more, true);
        Calendar now = Calendar.getInstance();
        now.set(Calendar.HOUR_OF_DAY,0);
        now.set(Calendar.MINUTE,0);
        now.set(Calendar.SECOND,0);
        now.set(Calendar.MILLISECOND,0);
        long today = now.getTimeInMillis();
        now.add(Calendar.DAY_OF_MONTH,-1);
        long yesterday = now.getTimeInMillis();
        // Preserve most-recent-first order across pages, using the entire
        // directory as the identity even for folders with the same basename.
        Map<String,List<JSONObject>> folders = new LinkedHashMap<>();
        for (JSONObject thread : threads.values()) {
            String path = thread.optString("project", "");
            folders.computeIfAbsent(path, k -> new ArrayList<>()).add(thread);
        }
        for (Map.Entry<String,List<JSONObject>> group : folders.entrySet()) {
            String path = group.getKey();
            LinearLayout header = ui.add(rows, ui.pad(ui.row(), 10, 9));
            ui.add(header, ui.icon(path.isEmpty() ? "chat" : "folder", ui.green, 24));
            ui.gap(header, 9);
            LinearLayout heading = ui.grow(header, ui.col());
            ui.add(heading, ui.single(folderName(path), 15, ui.ink, true));
            if (!path.isEmpty() && !path.equals(folderName(path))) {
                ui.gap(heading, 3);
                ui.add(heading, ui.single(path, 12, ui.muted, false))
                        .setEllipsize(android.text.TextUtils.TruncateAt.MIDDLE);
            }
            ui.gap(header, 6);
            ui.add(header, ui.text(String.valueOf(group.getValue().size()), 13, ui.muted, true));
            UiArt arrow = ui.add(header, ui.icon("down", ui.muted, 21));
            LinearLayout items = ui.add(rows, ui.col());
            boolean expand = !collapsed.contains(path) || !a.query.trim().isEmpty();
            items.setVisibility(expand ? View.VISIBLE : View.GONE);
            arrow.setRotation(expand ? 0 : -90);
            ui.click(header, ui.soft, 13, false, () -> {
                boolean show = items.getVisibility() == View.GONE;
                if (show) collapsed.remove(path); else collapsed.add(path);
                items.setVisibility(show ? View.VISIBLE : View.GONE);
                arrow.setRotation(show ? 0 : -90);
            });
            for (JSONObject thread : group.getValue()) addThread(items, thread, today, yesterday);
            ui.gap(rows, 10);
        }
    }

    static String folderName(String path) {
        if (path.isEmpty()) return "直接聊天";
        int end = path.length();
        while (end > 0 && (path.charAt(end - 1) == '/' || path.charAt(end - 1) == '\\')) end--;
        if (end == 0) return path;
        int start = 1 + Math.max(path.lastIndexOf('/', end - 1), path.lastIndexOf('\\', end - 1));
        return path.substring(start, end);
    }

    private void addThread(LinearLayout items, JSONObject thread, long today, long yesterday) {
        long updated = thread.optLong("updated") * 1000L;
        LinearLayout row = ui.add(items, ui.pad(ui.row(), 5, 12));
        ui.click(row, Color.TRANSPARENT, 14, false, () -> {
            if (!a.linkOK || !MainActivity.online(a.device)) { a.toast("请先连接电脑"); return; }
            new UiChat(a, thread).open();
        });
        boolean running = thread.optBoolean("running");
        UiArt glyph = ui.add(row, ui.icon(running ? "run" : a.archived ? "archive" : "chat",
                running ? ui.green : ui.muted, 28));
        ui.gap(row, 9);
        LinearLayout detail = ui.grow(row, ui.col());
        ui.add(detail, ui.single(MainActivity.title(thread), 15, ui.ink, false));
        ui.gap(row, 8);
        String stamp = updated >= yesterday && updated < today ? "昨天" :
                new SimpleDateFormat(updated >= today ? "HH:mm" : "M月d日", Locale.CHINA).format(new Date(updated));
        ui.add(row, ui.text(running ? "进行中" : stamp, 12, running ? ui.green : ui.muted, false));
        ui.divider(items);
    }
}
