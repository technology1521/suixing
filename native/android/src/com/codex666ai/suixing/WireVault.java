package com.codex666ai.suixing;

import android.content.Context;
import android.content.SharedPreferences;
import android.security.keystore.KeyGenParameterSpec;
import android.security.keystore.KeyProperties;

import java.nio.ByteBuffer;
import java.nio.charset.StandardCharsets;
import java.security.GeneralSecurityException;
import java.security.KeyStore;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Collections;
import java.util.List;
import java.util.Map;
import java.util.Base64;
import javax.crypto.Cipher;
import javax.crypto.KeyGenerator;
import javax.crypto.SecretKey;
import javax.crypto.spec.GCMParameterSpec;

/** AndroidKeyStore never exports the wrapping key. Bind each ciphertext to its storage slot. */
final class WireVault {
    private static final String ALIAS = "suixing.private.v2";
    private static final String PROVIDER = "AndroidKeyStore";
    private final SharedPreferences prefs;

    WireVault(Context context) {
        prefs = context.getApplicationContext().getSharedPreferences("mobile.v2", Context.MODE_PRIVATE);
    }

    String site() {
        return prefs.getString("selected", "");
    }

    List<String> savedSites() {
        List<String> sites = new ArrayList<>();
        for (Map.Entry<String, ?> entry : prefs.getAll().entrySet()) {
            if (entry.getKey().endsWith(".address") && entry.getValue() instanceof String) {
                sites.add((String) entry.getValue());
            }
        }
        Collections.sort(sites);
        return sites;
    }

    private void commit(SharedPreferences.Editor editor) throws MobileClient.Notice {
        if (!editor.commit()) throw new MobileClient.Notice("无法保存连接信息，请检查手机可用空间。");
    }

    // The address is canonical and contains no pairing code. The prefix is the
    // hash of that address, including its optional certificate pin.
    void select(String site, String prefix, byte[] newIdentity) throws MobileClient.Notice {
        SharedPreferences.Editor edit = prefs.edit().putString("selected", site)
                .putString(prefix + "address", site);
        if (newIdentity != null) {
            String slot = prefix + "identity";
            edit.putString(slot, wrap(slot, newIdentity));
        }
        commit(edit);
    }

    void clearSelection() throws MobileClient.Notice {
        commit(prefs.edit().remove("selected"));
    }

    void deleteSite(String site, String prefix) throws MobileClient.Notice {
        SharedPreferences.Editor edit = prefs.edit();
        if (site.equals(site())) edit.remove("selected");
        for (String key : prefs.getAll().keySet()) {
            if (key.startsWith(prefix)) edit.remove(key);
        }
        commit(edit);
    }

    boolean has(String slot) {
        return prefs.contains(slot);
    }

    void remove(String slot) throws MobileClient.Notice {
        commit(prefs.edit().remove(slot));
    }

    private SecretKey secret(boolean create) throws Exception {
        KeyStore store = KeyStore.getInstance(PROVIDER);
        store.load(null);
        SecretKey existing = (SecretKey) store.getKey(ALIAS, null);
        if (existing != null) return existing;
        if (!create) throw new GeneralSecurityException();
        KeyGenerator generator = KeyGenerator.getInstance(KeyProperties.KEY_ALGORITHM_AES, PROVIDER);
        generator.init(new KeyGenParameterSpec.Builder(ALIAS,
                KeyProperties.PURPOSE_ENCRYPT | KeyProperties.PURPOSE_DECRYPT)
                .setBlockModes(KeyProperties.BLOCK_MODE_GCM)
                .setEncryptionPaddings(KeyProperties.ENCRYPTION_PADDING_NONE)
                .setKeySize(256).build());
        return generator.generateKey();
    }

    private byte[] label(String slot) {
        return ("suixing.v2|" + slot).getBytes(StandardCharsets.UTF_8);
    }

    void put(String slot, byte[] value) throws MobileClient.Notice {
        commit(prefs.edit().putString(slot, wrap(slot, value)));
    }

    private String wrap(String slot, byte[] value) throws MobileClient.Notice {
        try {
            Cipher cipher = Cipher.getInstance("AES/GCM/NoPadding");
            cipher.init(Cipher.ENCRYPT_MODE, secret(true));
            cipher.updateAAD(label(slot));
            byte[] body = cipher.doFinal(value);
            byte[] iv = cipher.getIV();
            if (iv.length != 12) throw new GeneralSecurityException();
            byte[] full = ByteBuffer.allocate(iv.length + body.length).put(iv).put(body).array();
            return Base64.getEncoder().encodeToString(full);
        } catch (Exception ignored) {
            // Never propagate provider details or the contents of a preference.
        }
        throw new MobileClient.Notice("无法安全保存凭据，请解锁手机并检查可用空间。");
    }

    byte[] get(String slot) throws MobileClient.Notice {
        try {
            byte[] bytes = Base64.getDecoder().decode(prefs.getString(slot, ""));
            if (bytes.length < 28) throw new GeneralSecurityException();
            Cipher cipher = Cipher.getInstance("AES/GCM/NoPadding");
            cipher.init(Cipher.DECRYPT_MODE, secret(false),
                    new GCMParameterSpec(128, Arrays.copyOf(bytes, 12)));
            cipher.updateAAD(label(slot));
            return cipher.doFinal(bytes, 12, bytes.length - 12);
        } catch (Exception ignored) {
            throw new MobileClient.Notice("无法读取手机保存的连接信息。请解锁手机重试，或移除该服务后重新配对。");
        }
    }
}
