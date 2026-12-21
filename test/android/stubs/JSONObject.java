package org.json;

import com.google.gson.JsonObject;
import com.google.gson.JsonParser;

// Minimal org.json facade for the Gson runtime bundled with Android's command-line tools.
public final class JSONObject {
    final JsonObject value;
    public JSONObject() { this(new JsonObject()); }
    public JSONObject(String text) { this(JsonParser.parseString(text).getAsJsonObject()); }
    JSONObject(JsonObject data) { value = data; }
    public JSONObject put(String name, Object entry) {
        if (entry instanceof String) value.addProperty(name, (String) entry);
        else if (entry instanceof Boolean) value.addProperty(name, (Boolean) entry);
        else if (entry instanceof Number) value.addProperty(name, (Number) entry);
        else if (entry instanceof JSONArray) value.add(name, ((JSONArray) entry).value);
        else if (entry instanceof JSONObject) value.add(name, ((JSONObject) entry).value);
        else throw new IllegalArgumentException();
        return this;
    }
    public String getString(String key) { return value.get(key).getAsString(); }
    public String optString(String key) { return optString(key, ""); }
    public String optString(String key, String fallback) { return value.has(key) ? getString(key) : fallback; }
    public long optLong(String key) { return value.has(key) ? value.get(key).getAsLong() : 0; }
    public boolean optBoolean(String key) { return value.has(key) && value.get(key).getAsBoolean(); }
    public JSONObject getJSONObject(String key) { return new JSONObject(value.getAsJsonObject(key)); }
    public JSONArray getJSONArray(String key) { return new JSONArray(value.getAsJsonArray(key)); }
    public String toString() { return value.toString(); }
}
