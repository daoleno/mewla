package com.daoleno.mewla.phonedata

import org.json.JSONArray
import org.json.JSONObject

/**
 * Which kinds the person connected to which computer, and since when. By computer: switching to another one shares
 * nothing with it until they tap Connect there. [read] and [write] keep one string.
 */
class Connections(private val read: () -> String?, private val write: (String) -> Unit) {
    private val root: JSONObject = runCatching { JSONObject(read() ?: "{}") }.getOrElse { JSONObject() }
    private val computers: JSONObject = root.optJSONObject("computers") ?: JSONObject().also { root.put("computers", it) }

    /** Kind to when the person connected it (Unix ms). */
    @Synchronized
    fun of(computer: String): Map<String, Long> {
        val kinds = computers.optJSONObject(computer)?.optJSONObject("kinds") ?: return emptyMap()
        return kinds.keys().asSequence().associateWith { kinds.getLong(it) }
    }

    /** Connecting again makes it newer: a Disconnect on the computer from before no longer counts. */
    @Synchronized
    fun connect(computer: String, kind: String, now: Long) {
        val entry = computers.optJSONObject(computer) ?: JSONObject().also { computers.put(computer, it) }
        val kinds = entry.optJSONObject("kinds") ?: JSONObject().also { entry.put("kinds", it) }
        kinds.put(kind, now)
        val first = root.optJSONObject("first") ?: JSONObject().also { root.put("first", it) }
        if (!first.has(kind)) first.put(kind, now)
        write(root.toString())
    }

    /** Whether it was connected there. */
    @Synchronized
    fun disconnect(computer: String, kind: String): Boolean {
        val kinds = computers.optJSONObject(computer)?.optJSONObject("kinds") ?: return false
        if (kinds.remove(kind) == null) return false
        if (!anywhere(kind)) root.optJSONObject("first")?.remove(kind)
        write(root.toString())
        return true
    }

    /** No computer has it any more; returns whether one had. */
    @Synchronized
    fun disconnectEverywhere(kind: String): Boolean = computers.keys().asSequence().toList().count { disconnect(it, kind) } > 0

    /** Takes note of the kinds the computer can ask for, [said] by itself or known of its time; returns whether that is news. */
    @Synchronized
    fun known(computer: String, kinds: List<String>, said: Boolean): Boolean {
        val entry = computers.optJSONObject(computer) ?: return false
        if (entry.optJSONArray("knows")?.toString() == JSONArray(kinds).toString() && entry.optBoolean("said") == said) return false
        entry.put("knows", JSONArray(kinds)).put("said", said)
        write(root.toString())
        return true
    }

    /** The person turned the Extension off, or on again, on the computer; returns whether that is news. */
    @Synchronized
    fun turned(computer: String, off: Boolean): Boolean {
        val entry = computers.optJSONObject(computer) ?: return false
        if (entry.optBoolean("off") == off) return false
        entry.put("off", off)
        write(root.toString())
        return true
    }

    /** Whether any computer has [kind] and is not turned off: only then this phone keeps something for it. */
    @Synchronized
    fun inUse(kind: String): Boolean =
        computers.keys().asSequence().any { computers.getJSONObject(it).let { c -> !c.optBoolean("off") && c.optJSONObject("kinds")?.has(kind) == true } }

    /** Whether the computer has said itself what it knows. One put back to an older version keeps the word until it says another. */
    @Synchronized
    fun said(computer: String): Boolean = computers.optJSONObject(computer)?.optBoolean("said") == true

    /** Whether the computer can ask for [kind], as far as this phone has heard. */
    @Synchronized
    fun knows(computer: String, kind: String): Boolean = computers.optJSONObject(computer)?.optJSONArray("knows")?.let { list -> (0 until list.length()).any { list.getString(it) == kind } } ?: true

    /** Whether any computer has [kind]: the system's permission is given back with the last one. */
    @Synchronized
    fun anywhere(kind: String): Boolean = computers.keys().asSequence().any { computers.getJSONObject(it).optJSONObject("kinds")?.has(kind) == true }

    /** When the person first connected [kind] to a computer, since it was last given back. */
    @Synchronized
    fun first(kind: String): Long? = root.optJSONObject("first")?.takeIf { it.has(kind) }?.getLong(kind)

    /** Drops the computers this phone is no longer paired with; returns the kinds that nothing has any more. */
    @Synchronized
    fun keep(paired: Collection<String>): List<String> {
        val gone = computers.keys().asSequence().filter { it !in paired }.toList()
        if (gone.isEmpty()) return emptyList()
        val had = gone.flatMap { of(it).keys }.distinct()
        gone.forEach { computers.remove(it) }
        val free = had.filter { !anywhere(it) }
        free.forEach { root.optJSONObject("first")?.remove(it) }
        write(root.toString())
        return free
    }

    /** Whether the computer still thinks something is connected here: it has to hear of the last disconnect. */
    @Synchronized
    fun owesNews(computer: String): Boolean = computers.optJSONObject(computer)?.optBoolean("told") == true && of(computer).isEmpty()

    /** The computer was told what is connected. */
    @Synchronized
    fun told(computer: String) {
        val entry = computers.optJSONObject(computer) ?: return
        val any = of(computer).isNotEmpty()
        if (entry.optBoolean("told") == any) return
        entry.put("told", any)
        write(root.toString())
    }
}
