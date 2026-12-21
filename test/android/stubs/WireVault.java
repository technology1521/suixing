package com.codex666ai.suixing;

import android.content.Context;
import java.util.ArrayList;
import java.util.List;
import java.util.HashMap;
import java.util.Map;

// JVM-only replacement for AndroidKeyStore. Never writes credentials to disk.
final class WireVault {
    private static final Map<String, byte[]> entries = new HashMap<>();
    private static final Map<String, String> names = new HashMap<>();
    private static String site = "";

    WireVault(Context unused) {}
    String site() { return site; }
    List<String> savedSites() { return new ArrayList<>(names.values()); }
    void select(String next, String prefix, byte[] identity) {
        site = next;
        names.put(prefix, next);
        if (identity != null) put(prefix + "identity", identity);
    }
    void clearSelection() { site = ""; }
    void deleteSite(String target, String prefix) {
        if (target.equals(site)) clearSelection();
        names.remove(prefix);
        entries.keySet().removeIf(key -> key.startsWith(prefix));
    }
    static boolean empty() { return entries.isEmpty() && names.isEmpty() && site.isEmpty(); }
    boolean has(String slot) { return entries.containsKey(slot); }
    void remove(String slot) { entries.remove(slot); }
    byte[] get(String slot) { return entries.get(slot).clone(); }
    void put(String slot, byte[] bytes) { entries.put(slot, bytes.clone()); }
}
