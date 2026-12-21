package org.json;

import com.google.gson.JsonArray;
import com.google.gson.JsonParser;

public final class JSONArray {
    final JsonArray value;
    public JSONArray() { this(new JsonArray()); }
    public JSONArray(String text) { this(JsonParser.parseString(text).getAsJsonArray()); }
    JSONArray(JsonArray data) { value = data; }
    public JSONArray put(JSONObject obj) { value.add(obj.value); return this; }
    public int length() { return value.size(); }
    public JSONObject getJSONObject(int i) { return new JSONObject(value.get(i).getAsJsonObject()); }
}
