package com.codex666ai.suixing;

import org.json.JSONArray;
import org.json.JSONObject;

import java.util.ArrayList;
import java.util.Iterator;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Locale;
import java.util.Map;

/** Local demo. All state lives in memory and all actions affect only these sample conversations. */
final class DemoData {
    private static final String WINDOWS = "demo-office";
    private static final String LINUX = "demo-lab";
    private final List<Chat> chats = new ArrayList<>();
    private long sequence;

    private static JSONObject field(String key, Object value) throws Exception {
        return new JSONObject().put(key, value);
    }

    private static final class Chat {
        final String device;
        final String id;
        final String title;
        final String path;
        final boolean archived;
        final List<String[]> lines = new ArrayList<>();
        long updated;
        String turn = "";

        Chat(String device, String id, String title, String path, boolean archived, int minutes,
             String question, String answer) {
            this.device = device;
            this.id = id;
            this.title = title;
            this.path = path;
            this.archived = archived;
            updated = System.currentTimeMillis() / 1000 - 60L * minutes;
            add("user", question);
            add("assistant", answer);
        }

        void add(String role, String text) { lines.add(new String[] { role, text }); }

        JSONObject thread() throws Exception {
            return field("id", id).put("title", title).put("project", path).put("updated", updated)
                    .put("archived", archived).put("running", !turn.isEmpty());
        }

        JSONObject read() throws Exception {
            JSONArray messages = new JSONArray();
            JSONArray approvals = new JSONArray();
            for (int i = 0; i < lines.size(); i++) {
                String[] line = lines.get(i);
                messages.put(field("id", id + "-" + i).put("role", line[0]).put("text", line[1]));
            }
            if (!turn.isEmpty()) {
                approvals.put(field("id", turn + "-approval").put("kind", "command")
                        .put("detail", "模拟运行项目测试，电脑不会执行真实命令。\n\nnpm test"));
            }
            return field("thread", thread()).put("messages", messages).put("approvals", approvals)
                    .put("turn", turn).put("canSend", !archived && turn.isEmpty());
        }
    }

    DemoData() {
        String shop = "D:\\Projects\\storefront";
        chats.add(new Chat(WINDOWS, "cart", "修复购物车数量同步", shop, false, 3,
                "修改数量后，结算页显示的还是旧数据。", "结算页读取了上次的缓存。我已经补上刷新逻辑，可以继续跑一遍测试。"));
        chats.add(new Chat(WINDOWS, "feedback", "整理本周用户反馈", "D:\\Projects\\feedback", false, 45,
                "本周反馈主要集中在哪些地方？", "发货、支付和通知三类问题最多。发货问题里有 8 条提到了物流更新延迟。"));
        chats.add(new Chat(WINDOWS, "onboarding", "适配小屏手机引导页", shop, false, 110,
                "帮我看看输入框和按钮的位置。", "在小屏手机上，键盘会遮住下一步按钮。我已经调整了底部留白。"));
        chats.add(new Chat(WINDOWS, "report", "导出项目日报", "D:\\Projects\\reports", false, 1500,
                "整理昨天的改动。", "昨天有 12 项更新，已按模块整理。"));
        chats.add(new Chat(WINDOWS, "archive", "上个月的测试记录", "D:\\Projects\\qa", true, 46000,
                "这次测试可以归档了吗？", "测试已通过，报告已保存。"));
        chats.add(new Chat(LINUX, "latency", "排查订单页响应时间", "/work/orders", false, 9,
                "哪些请求花的时间最长？", "订单汇总查询耗时最长。我整理了两组可以复测的样例。"));
        chats.add(new Chat(LINUX, "build", "查看最新构建日志", "/work/frontend", false, 85,
                "这次构建成功了吗？", "构建已完成，所有静态资源都已生成。"));
        chats.add(new Chat(LINUX, "backup", "核对数据库备份", "/work/backup", false, 1530,
                "检查备份结果。", "最近一次备份通过完整性检查。"));
        chats.add(new Chat(LINUX, "archive2", "历史发布报告", "/work/releases", true, 8200,
                "核对上次发布的版本。", "上次发布使用了同一批前后端构建。"));
    }

    JSONObject account() throws Exception {
        return field("id", 1).put("name", "离线体验").put("demo", true);
    }

    JSONArray devices() throws Exception {
        JSONArray devices = new JSONArray();
        for (String id : new String[]{WINDOWS, LINUX}) {
            for (Chat chat : chats) {
                if (!id.equals(chat.device)) continue;
                boolean win = WINDOWS.equals(id);
                devices.put(field("id", id).put("name", win ? "办公电脑" : "开发工作机")
                        .put("os", win ? "windows" : "linux").put("online", true).put("paired", true));
                break;
            }
        }
        return devices;
    }

    void forget(String id) {
        Iterator<Chat> iterator = chats.iterator();
        while (iterator.hasNext()) if (iterator.next().device.equals(id)) iterator.remove();
    }

    JSONObject call(String device, JSONObject body) throws Exception {
        String op = body.optString("op");
        if ("projects".equals(op) || "create".equals(op)) {
            Map<String,String> folders = new LinkedHashMap<>();
            for (Chat chat : chats) {
                if (chat.device.equals(device) && !chat.archived && !chat.path.isEmpty()
                        && !chat.id.startsWith("new-")) folders.putIfAbsent(chat.path, chat.id);
            }
            if ("projects".equals(op)) {
                JSONArray rows = new JSONArray();
                for (Map.Entry<String,String> entry : folders.entrySet()) {
                    rows.put(field("id", entry.getValue()).put("path", entry.getKey()));
                }
                return field("projects", rows);
            }
            String project = body.optString("project");
            String text = body.optString("text").trim();
            String path = "";
            for (Map.Entry<String,String> entry : folders.entrySet()) {
                if (project.equals(entry.getValue())) path = entry.getKey();
            }
            if (text.isEmpty() || !project.isEmpty() && path.isEmpty()) {
                throw new MobileClient.Notice("请选择有效的项目并填写消息。");
            }
            Chat created = new Chat(device, "new-" + (++sequence), text, path, false, 0,
                    text, "已经收到你的第一条消息。这是本地演示，你可以继续聊。");
            chats.add(0, created);
            return field("thread", created.thread());
        }
        if ("list".equals(op)) {
            String term = body.optString("search", "").trim().toLowerCase(Locale.ROOT);
            JSONArray rows = new JSONArray();
            for (Chat chat : chats) {
                if (chat.device.equals(device) && chat.archived == body.optBoolean("archived") &&
                        chat.title.toLowerCase(Locale.ROOT).contains(term)) rows.put(chat.thread());
            }
            return field("threads", rows);
        }
        for (Chat chat : chats) {
            if (!chat.device.equals(device) || !chat.id.equals(body.optString("thread"))) continue;
            if ("read".equals(op)) return chat.read();
            if (chat.archived) throw new MobileClient.Notice("归档会话只能查看。");
            if ("send".equals(op)) {
                if (!chat.turn.isEmpty()) throw new MobileClient.Notice("请先处理当前任务。");
                chat.add("user", body.optString("text"));
                chat.add("progress", "已收到演示消息。你可以确认或拒绝本次模拟测试。");
                chat.turn = "turn-" + (++sequence);
                chat.updated = System.currentTimeMillis() / 1000;
                return field("turn", chat.turn);
            }
            if (chat.turn.isEmpty() || !chat.turn.equals(body.optString("turn", chat.turn))) {
                throw new MobileClient.Notice("这项任务已经结束。");
            }
            if ("stop".equals(op)) {
                chat.add("error", "本次模拟任务已停止。");
            } else if ("decide".equals(op) && (chat.turn + "-approval").equals(body.optString("approval"))) {
                if (body.optBoolean("allow")) {
                    chat.add("action", "模拟项目测试 · 已完成");
                    chat.add("assistant", "12 项模拟测试全部通过。演示期间没有操作真实电脑。");
                } else chat.add("assistant", "已取消模拟测试。");
            } else throw new MobileClient.Notice("演示操作无效，请刷新会话。");
            chat.turn = "";
            return new JSONObject();
        }
        throw new MobileClient.Notice("找不到示例会话，请重新打开。");
    }
}
