package com.codex666ai.suixing;

import android.app.Activity;
import android.app.Instrumentation;
import android.os.Bundle;
import java.util.regex.Matcher;
import java.util.regex.Pattern;
import org.json.JSONArray;
import org.json.JSONObject;

/** Isolated emulator package. Phase two runs in a fresh process to test AndroidKeyStore. */
public final class DeviceTest extends Instrumentation {
    private Bundle params;
    private String phase = "startup";

    @Override public void onCreate(Bundle args) {
        super.onCreate(args);
        params = args;
        start();
    }

    private void check(boolean value) {
        if (!value) throw new AssertionError(phase);
    }

    private void result(int status, String key, String value) {
        Bundle data = new Bundle();
        data.putString(key, value);
        if (status == 1) sendStatus(status, data);
        else finish(status, data);
    }

    @Override public void onStart() {
        try {
            String site = params.getString("origin");
            check(site.matches("https://127[.]0[.]0[.]1:[0-9]{1,5}"));
            MobileClient client = new MobileClient(getTargetContext());
            String pin = params.getString("pin");
            check(pin.matches("[0-9a-f]{64}"));
            String address = site + "#sha256=" + pin;
            if ("pair".equals(params.getString("phase"))) {
                phase = "pin";
                check(!client.signedIn() && client.savedSites().isEmpty());
                String wrong = address.substring(0, address.length() - 1) + (address.endsWith("0") ? "1" : "0");
                for (String rejected : new String[] { site, wrong }) {
                    client.setSite(rejected);
                    try {
                        client.devices();
                        throw new AssertionError("untrusted certificate");
                    } catch (MobileClient.Notice expected) {
                        check(expected.getMessage().contains("安全连接"));
                    }
                }
                phase = "pair";
                String code = client.setSite(address + "&code=" + params.getString("pair"));
                check(code.equals(params.getString("pair")) && address.equals(client.site()));
                check(client.account().getLong("id") > 0 && client.savedSites().size() == 3);
                for (String saved : client.savedSites()) check(!saved.contains("code="));
                client.removeSite(wrong);
                JSONObject device = client.pair(code, prompt -> {
                    Matcher checkCode = Pattern.compile("[0-9]{6}").matcher(prompt);
                    check(checkCode.find());
                    result(1,"confirm",checkCode.group());
                });
                check(device.getBoolean("paired") && device.getBoolean("online"));
            } else {
                phase = "restore";
                check(client.site().equals(address) && client.signedIn() && client.savedSites().size() == 2);
                long owner = client.account().getLong("id");
                client.setSite(site);
                check(owner != client.account().getLong("id"));
                client.setSite(address);
                check(owner == client.account().getLong("id"));
                client.removeSite(site);
                JSONObject device = client.devices().getJSONObject(0);
                check(device.getBoolean("paired") && device.getBoolean("online"));
                String id = device.getString("id");
                phase = "history";
                JSONArray rows = client.call(id, new JSONObject().put("op","list")).getJSONArray("threads");
                String thread = rows.getJSONObject(0).getString("id");
                check(rows.length() == 1 && thread.equals(params.getString("thread")));
                JSONObject read = new JSONObject().put("op","read").put("thread",thread);
                check(client.call(id,read).getJSONArray("messages").toString().contains("电脑端已就绪"));
                phase = "execution";
                client.call(id, new JSONObject().put("op","send").put("thread",thread)
                        .put("text","请在当前项目写入验收文件。"));
                boolean completed = false;
                for (int i = 0; i < 30; i++) {
                    Thread.sleep(500);
                    JSONObject page = client.call(id,read);
                    if (page.getJSONArray("messages").toString().contains("已处理手机发起的文件任务")) {
                        completed = true;
                        break;
                    }
                }
                check(completed);
                phase = "revoke";
                client.forget(id);
                check(client.devices().length() == 0);
                client.removeSite(address);
                check(!client.signedIn() && client.savedSites().isEmpty());
                client.setSite(address);
                check(owner != client.account().getLong("id"));
                client.removeSite(address);
            }
            result(Activity.RESULT_OK,"verified",phase);
        } catch (Throwable error) {
            String cause = error instanceof MobileClient.Notice ? error.getMessage() : error.getClass().getSimpleName();
            result(Activity.RESULT_CANCELED,"failed",phase + " " + cause);
        }
    }
}
