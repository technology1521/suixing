package com.codex666ai.suixing;

import org.json.JSONArray;
import org.json.JSONObject;

/** Run on a JVM using the same Android stubs and Gson dependency as test/android/run.py. */
public final class CreateDemoTest {
    public static void main(String[] args) throws Exception {
        DemoData demo = new DemoData();
        String pc = demo.devices().getJSONObject(0).getString("id");
        String other = demo.devices().getJSONObject(1).getString("id");
        JSONObject list = new JSONObject().put("op", "list");
        int before = demo.call(pc, list).getJSONArray("threads").length();
        JSONArray projects = demo.call(pc, new JSONObject().put("op", "projects")).getJSONArray("projects");
        if (projects.length() != 3) throw new AssertionError("Expected unique, non-archived project folders");
        JSONObject selected = projects.getJSONObject(0);
        JSONObject request = new JSONObject().put("op", "create")
                .put("project", selected.getString("id")).put("text", "first");
        JSONObject created = demo.call(pc, request).getJSONObject("thread");
        if (!selected.getString("path").equals(created.getString("project"))) throw new AssertionError();
        JSONObject read = new JSONObject().put("op", "read").put("thread", created.getString("id"));
        JSONArray messages = demo.call(pc, read).getJSONArray("messages");
        if (messages.length() != 2 || !messages.getJSONObject(0).getString("text").equals("first")) {
            throw new AssertionError("First message missing or duplicated");
        }
        try {
            demo.call(other, request);
            throw new AssertionError("Project from another computer accepted");
        } catch (MobileClient.Notice expected) { }
        request.put("project", "");
        JSONObject direct = demo.call(pc, request).getJSONObject("thread");
        if (!direct.getString("project").isEmpty() || direct.getString("id").equals(created.getString("id"))) {
            throw new AssertionError("Direct chat must be independent");
        }
        if (demo.call(pc, list).getJSONArray("threads").length() != before + 2) throw new AssertionError();
        System.out.println("PASS new project conversation, single first message, cross-device rejection and direct chat");
    }
}
