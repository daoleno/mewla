package com.daoleno.mewla.phonedata

import android.Manifest
import android.annotation.SuppressLint
import android.content.Context
import android.location.Location
import android.location.LocationListener
import android.location.LocationManager
import android.os.Build
import android.os.Bundle
import android.os.Looper
import android.os.SystemClock
import androidx.activity.ComponentActivity
import kotlinx.coroutines.MainScope
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.launch
import kotlinx.coroutines.withTimeoutOrNull
import org.json.JSONObject
import java.time.ZoneId
import kotlin.math.roundToInt

/**
 * Where the phone is, when asked and at no other time. "All the time" is a step of its own in Android's settings, so
 * Connect asks only for while Mewla is open and the kind's sheet leads there. The Play build has no such step. Mirrors daemon/phonedata/records.go.
 */
class LocationKind : DataKind {
    override val name = "location"

    override suspend fun access(context: Context): Access {
        val allowed = when {
            has(context, Manifest.permission.ACCESS_FINE_LOCATION) -> listOf("exact")
            has(context, Manifest.permission.ACCESS_COARSE_LOCATION) -> listOf("approximate")
            else -> emptyList()
        }
        val always = declares(context, Manifest.permission.ACCESS_BACKGROUND_LOCATION)
        return Access("ready", allowed, background = always && (Build.VERSION.SDK_INT < 29 || has(context, Manifest.permission.ACCESS_BACKGROUND_LOCATION)), onlyOpen = !always)
    }

    override suspend fun ask(activity: ComponentActivity) = activity.askFor(arrayOf(Manifest.permission.ACCESS_FINE_LOCATION, Manifest.permission.ACCESS_COARSE_LOCATION)) { access(activity).allowed.isNotEmpty() }

    override suspend fun giveBack(context: Context) =
        returnPermissions(context, listOf(Manifest.permission.ACCESS_FINE_LOCATION, Manifest.permission.ACCESS_COARSE_LOCATION, Manifest.permission.ACCESS_BACKGROUND_LOCATION).filter { declares(context, it) })

    override suspend fun look(context: Context): JSONObject = JSONObject()

    /** "background": Android leads to its page with "Allow all the time"; refused twice, only the app's settings are left. */
    override fun open(activity: ComponentActivity, page: String, app: String?) {
        val all = Manifest.permission.ACCESS_BACKGROUND_LOCATION
        if (page != "background" || Build.VERSION.SDK_INT < 29 || !declares(activity, all)) return appSettings(activity)
        MainScope().launch { activity.askFor(arrayOf(all)) { has(activity, all) } }
    }

    override suspend fun answer(context: Context, args: JSONObject, screen: ComponentActivity?): JSONObject {
        if (args.optString("op") != "now") throw Refused(Refused.FAILED, "This Mewla app cannot do that yet; update it")
        val exact = has(context, Manifest.permission.ACCESS_FINE_LOCATION)
        val place = try {
            here(context, exact)
        } catch (e: SecurityException) {
            throw Refused(Refused.TAKEN_BACK)
        } ?: throw Refused(Refused.FAILED, "The phone found no position just now; near a window or outside it may")
        val old = (SystemClock.elapsedRealtimeNanos() - place.elapsedRealtimeNanos) / 1_000_000_000
        return JSONObject().put("lat", (place.latitude * 1e5).roundToInt() / 1e5).put("lon", (place.longitude * 1e5).roundToInt() / 1e5)
            .put("accuracy_m", place.accuracy.roundToInt()).put("at", moment(System.currentTimeMillis() - old * 1000, ZoneId.systemDefault())).apply {
                if (!exact) put("approximate", true)
                if (old > 120) put("measured_minutes_ago", old / 60)
            }
    }

    /** A fresh position from whichever way finds one first, good enough or the best within the time; else the last the phone knows. */
    @SuppressLint("MissingPermission")
    private suspend fun here(context: Context, exact: Boolean): Location? {
        val locations = context.getSystemService(LocationManager::class.java)
        if (!locations.isLocationEnabled) throw Refused(Refused.FAILED, "Location is switched off on the phone")
        val ways = locations.getProviders(true).filter { it != LocationManager.PASSIVE_PROVIDER && (exact || it != LocationManager.GPS_PROVIDER) }
        val heard = Channel<Location>(Channel.UNLIMITED)
        val listener = object : LocationListener {
            override fun onLocationChanged(location: Location) {
                heard.trySend(location)
            }
            override fun onProviderDisabled(provider: String) = Unit
            override fun onProviderEnabled(provider: String) = Unit
            @Deprecated("Before Android 10 its absence crashes")
            override fun onStatusChanged(provider: String?, status: Int, extras: Bundle?) = Unit
        }
        var best: Location? = null
        try {
            ways.forEach { locations.requestLocationUpdates(it, 0L, 0f, listener, Looper.getMainLooper()) }
            withTimeoutOrNull(FIX_MS) {
                while (best == null || (exact && best!!.accuracy > GOOD_M)) heard.receive().let { if (best == null || it.accuracy < best!!.accuracy) best = it }
            }
        } finally {
            locations.removeUpdates(listener)
        }
        return best ?: locations.allProviders.mapNotNull { runCatching { locations.getLastKnownLocation(it) }.getOrNull() }.maxByOrNull { it.elapsedRealtimeNanos }
    }

    private companion object {
        /** Inside the time a push leaves (PhoneData.ASK_MS). */
        const val FIX_MS = 10_000L
        const val GOOD_M = 50f
    }
}
