package com.daoleno.mewla.phonedata

import org.json.JSONArray
import org.json.JSONObject

/**
 * The frames on the phone's data WebSocket to its computer (/phone/data). Mirrors daemon/phonedata/protocol.go:
 * change them together.
 */
object DataFrames {
    const val VERSION = 1
    const val PATH = "/phone/data"
    /** What the link's signature is for (daemon/server/phone_data.go). */
    const val PURPOSE = "mewla-phone-data"

    fun hello(model: String, sdk: Int, appVersion: String, timezone: String, kinds: List<KindState>): JSONObject =
        JSONObject().put("type", "hello").put("version", VERSION).put("model", model).put("sdk", sdk)
            .put("app_version", appVersion).put("timezone", timezone).put("kinds", list(kinds))

    fun kinds(kinds: List<KindState>): JSONObject = JSONObject().put("type", "kinds").put("kinds", list(kinds))

    private fun list(kinds: List<KindState>) = JSONArray(
        kinds.map { k ->
            JSONObject().put("kind", k.kind).put("since", k.since).put("allowed", JSONArray(k.allowed)).put("background", k.background)
        },
    )

    fun answer(id: String, data: JSONObject): JSONObject = JSONObject().put("type", "result").put("id", id).put("ok", true).put("data", data)

    fun refusal(id: String, code: String, error: String): JSONObject =
        JSONObject().put("type", "result").put("id", id).put("ok", false).put("code", code).put("error", error)
}

/** One kind the person connected to the computer the link goes to. */
data class KindState(val kind: String, val since: Long, val allowed: List<String>, val background: Boolean)

/** Why the phone did not answer; [code] is one of daemon/phonedata/protocol.go's. */
class Refused(val code: String, message: String = code) : Exception(message) {
    companion object {
        const val NOT_CONNECTED = "not_connected"
        const val TAKEN_BACK = "taken_back"
        const val OPEN_APP = "open_app"
        const val UNSUPPORTED = "unsupported"
        const val FAILED = "failed"
    }
}
