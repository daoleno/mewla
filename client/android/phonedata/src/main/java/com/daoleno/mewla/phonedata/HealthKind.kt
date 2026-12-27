package com.daoleno.mewla.phonedata

import android.content.ActivityNotFoundException
import android.content.ComponentName
import android.content.Context
import android.content.Intent
import android.content.pm.PackageInfo
import android.content.pm.PackageManager
import android.net.Uri
import android.os.Build
import android.os.RemoteException
import androidx.activity.ComponentActivity
import androidx.health.connect.client.HealthConnectClient
import androidx.health.connect.client.HealthConnectFeatures
import androidx.health.connect.client.PermissionController
import androidx.health.connect.client.aggregate.AggregateMetric
import androidx.health.connect.client.aggregate.AggregationResult
import androidx.health.connect.client.permission.HealthPermission
import androidx.health.connect.client.records.ActiveCaloriesBurnedRecord
import androidx.health.connect.client.records.DistanceRecord
import androidx.health.connect.client.records.ExerciseSessionRecord
import androidx.health.connect.client.records.HeartRateRecord
import androidx.health.connect.client.records.OxygenSaturationRecord
import androidx.health.connect.client.records.Record
import androidx.health.connect.client.records.SleepSessionRecord
import androidx.health.connect.client.records.StepsRecord
import androidx.health.connect.client.records.metadata.DataOrigin
import androidx.health.connect.client.request.AggregateGroupByDurationRequest
import androidx.health.connect.client.request.AggregateGroupByPeriodRequest
import androidx.health.connect.client.request.ReadRecordsRequest
import androidx.health.connect.client.time.TimeRangeFilter
import kotlinx.coroutines.suspendCancellableCoroutine
import org.json.JSONArray
import org.json.JSONObject
import java.io.IOException
import java.time.Duration
import java.time.Instant
import java.time.LocalDate
import java.time.Period
import java.time.ZoneId
import java.time.ZoneOffset
import java.time.ZonedDateTime
import java.util.concurrent.atomic.AtomicInteger
import kotlin.coroutines.resume
import kotlin.math.roundToInt
import kotlin.reflect.KClass

/**
 * Health: what the person's other apps shared with Health Connect, read only. The seven parts are the computer's
 * words for them (daemon/phonedata/health.go healthKinds). [since] is when the person first connected Health here:
 * without the history permission Health Connect shows nothing from more than 30 days before.
 */
class HealthKind(private val since: () -> Long?) : DataKind {
    override val name = "health"

    override suspend fun access(context: Context): Access = when (HealthConnectClient.getSdkStatus(context)) {
        HealthConnectClient.SDK_AVAILABLE -> {
            val granted = HealthConnectClient.getOrCreate(context).permissionController.getGrantedPermissions()
            Access("ready", PARTS.filter { permission(it.value) in granted }.keys.toList(), BACKGROUND in granted)
        }
        HealthConnectClient.SDK_UNAVAILABLE_PROVIDER_UPDATE_REQUIRED -> Access("update")
        else -> Access("unsupported")
    }

    override suspend fun ask(activity: ComponentActivity) {
        val client = client(activity)
        val wanted = PARTS.values.map(::permission).toMutableSet()
        if (offers(client, HealthConnectFeatures.FEATURE_READ_HEALTH_DATA_IN_BACKGROUND)) wanted += BACKGROUND
        if (offers(client, HealthConnectFeatures.FEATURE_READ_HEALTH_DATA_HISTORY)) wanted += HISTORY
        val before = client.permissionController.getGrantedPermissions()
        val asked = System.currentTimeMillis()
        suspendCancellableCoroutine { done ->
            lateinit var sheet: androidx.activity.result.ActivityResultLauncher<Set<String>>
            // registry.register with no lifecycle: this is called from a tap, long after the activity started.
            sheet = activity.activityResultRegistry.register("mewla-health-${calls.incrementAndGet()}", PermissionController.createRequestPermissionResultContract()) {
                sheet.unregister()
                if (done.isActive) done.resume(Unit)
            }
            done.invokeOnCancellation { activity.runOnUiThread { sheet.unregister() } }
            sheet.launch(wanted)
        }
        // Refused twice, the system answers without showing its sheet: its settings page is the way left.
        val after = client.permissionController.getGrantedPermissions()
        if (after == before && PARTS.values.none { permission(it) in after } && System.currentTimeMillis() - asked < NO_SHEET_MS) open(activity, "permissions", null)
    }

    override suspend fun giveBack(context: Context) {
        if (HealthConnectClient.getSdkStatus(context) == HealthConnectClient.SDK_AVAILABLE) client(context).permissionController.revokeAllPermissions()
    }

    override suspend fun answer(context: Context, args: JSONObject): JSONObject {
        val ask = try {
            HealthAsk.of(args)
        } catch (e: Exception) {
            throw Refused(Refused.FAILED, "The question could not be read: ${e.message}")
        }
        return reading { read(context, ask) }
    }

    private suspend fun read(context: Context, ask: HealthAsk): JSONObject {
        val client = client(context)
        val granted = client.permissionController.getGrantedPermissions()
        if (PARTS.values.none { permission(it) in granted }) throw Refused(Refused.TAKEN_BACK)
        val zone = ZoneId.systemDefault()
        // Asking for more than 30 days before the first grant is an error without the history permission.
        val earliest = if (HISTORY in granted) null else since()?.let { Instant.ofEpochMilli(it).atZone(zone).toLocalDate().minusDays(29) }
        val from = if (earliest != null && earliest > ask.from) earliest else ask.from
        val days = HealthDays(ask)
        val missing = JSONArray()
        val sources = JSONArray()
        val samples = JSONObject()
        fun lacks(kind: String, why: String) = missing.put(JSONObject().put("kind", kind).put("why", why))

        for (kind in ask.kinds) {
            val part = PARTS[kind] ?: continue
            if (permission(part) !in granted) {
                lacks(kind, "not_allowed")
                continue
            }
            if (from > ask.to) {
                lacks(kind, "no_data")
                continue
            }
            val newest: Map<String, Instant> = when (kind) {
                "sleep" -> {
                    // A night belongs to the day it ended: it may have begun the evening before the first day.
                    val nights = records(client, SleepSessionRecord::class, from.minusDays(1).coerceAtLeast(earliest ?: LocalDate.MIN), ask.to, zone).first
                        .map(::night).filter { it.end.toLocalDate() in from..ask.to }
                    val shown = days.sleep(nights)
                    if (ask.samples && shown.isNotEmpty()) samples.put(kind, stages(shown))
                    nights.groupBy { it.app }.mapValues { (_, all) -> all.maxOf { it.end.toInstant() } }
                }
                "workouts" -> {
                    val workouts = records(client, ExerciseSessionRecord::class, from, ask.to, zone).first.map(::workout)
                    days.workouts(workouts)
                    workouts.groupBy { it.app }.mapValues { (_, all) -> all.maxOf { it.end.toInstant() } }
                }
                "oxygen" -> {
                    val (readings, all) = records(client, OxygenSaturationRecord::class, from, ask.to, zone)
                    // Cut off at the cap: the oldest day in it may be half a day.
                    val first = if (all || readings.isEmpty()) from else readings.minOf { it.time }.atZone(zone).toLocalDate().plusDays(1)
                    if (!all) lacks(kind, "too_many")
                    days.oxygen(readings.map { it.time.atZone(it.zoneOffset ?: zone.rules.getOffset(it.time)) to it.percentage.value }.filter { it.first.toLocalDate() >= first })
                    readings.groupBy { it.metadata.dataOrigin.packageName }.mapValues { (_, r) -> r.maxOf { it.time } }
                }
                else -> {
                    val origins = totals(client, kind, from, ask.to, days)
                    if (ask.samples && kind == "heart_rate" && days.has(kind)) samples.put(kind, hours(client, from, ask.to, zone))
                    origins.associate { it.packageName to newest(client, part, it, from, ask.to) }.filterValues { it != null }.mapValues { it.value!! }
                }
            }
            if (!days.has(kind)) lacks(kind, "no_data")
            for ((app, at) in newest.entries.sortedByDescending { it.value }) {
                sources.put(JSONObject().put("kind", kind).put("app", label(context, app)).put("package", app).put("newest", at.atZone(zone).toOffsetDateTime().withNano(0).toString()))
            }
        }
        val answer = JSONObject().put("timezone", zone.id).put("days", days.json()).put("sources", sources).put("missing", missing)
        if (samples.length() > 0) answer.put("samples", samples)
        if (from > ask.from) answer.put("earliest", from.toString())
        return answer
    }

    /** Day sums as Health Connect adds them up: two apps that counted the same steps count once. */
    private suspend fun totals(client: HealthConnectClient, kind: String, from: LocalDate, to: LocalDate, days: HealthDays): Set<DataOrigin> {
        val metrics: Set<AggregateMetric<*>> = when (kind) {
            "steps" -> setOf(StepsRecord.COUNT_TOTAL)
            "distance" -> setOf(DistanceRecord.DISTANCE_TOTAL)
            "active_calories" -> setOf(ActiveCaloriesBurnedRecord.ACTIVE_CALORIES_TOTAL)
            else -> setOf(HeartRateRecord.BPM_AVG, HeartRateRecord.BPM_MIN, HeartRateRecord.BPM_MAX)
        }
        val origins = mutableSetOf<DataOrigin>()
        val range = TimeRangeFilter.between(from.atStartOfDay(), to.plusDays(1).atStartOfDay())
        for (bucket in client.aggregateGroupByPeriod(AggregateGroupByPeriodRequest(metrics, range, Period.ofDays(1)))) {
            val value: Any = when (kind) {
                "steps" -> bucket.result[StepsRecord.COUNT_TOTAL]
                "distance" -> bucket.result[DistanceRecord.DISTANCE_TOTAL]?.let { JSONObject().put("km", (it.inKilometers * 100).roundToInt() / 100.0) }
                "active_calories" -> bucket.result[ActiveCaloriesBurnedRecord.ACTIVE_CALORIES_TOTAL]?.let { JSONObject().put("kcal", it.inKilocalories.roundToInt()) }
                else -> beats(bucket.result)
            } ?: continue
            days.put(bucket.startTime.toLocalDate(), kind, value)
            origins += bucket.result.dataOrigins
        }
        return origins
    }

    private suspend fun hours(client: HealthConnectClient, from: LocalDate, to: LocalDate, zone: ZoneId): JSONArray {
        val end = minOf(to.plusDays(1).atStartOfDay(zone).toInstant(), Instant.now())
        val request = AggregateGroupByDurationRequest(
            setOf(HeartRateRecord.BPM_AVG, HeartRateRecord.BPM_MIN, HeartRateRecord.BPM_MAX),
            TimeRangeFilter.between(from.atStartOfDay(zone).toInstant(), end), Duration.ofHours(1),
        )
        return JSONArray(client.aggregateGroupByDuration(request).mapNotNull { hour ->
            beats(hour.result)?.put("at", hour.startTime.atZone(zone).toOffsetDateTime().toString())
        })
    }

    private fun beats(result: AggregationResult): JSONObject? {
        val avg = result[HeartRateRecord.BPM_AVG] ?: return null
        return JSONObject().put("avg", avg).put("min", result[HeartRateRecord.BPM_MIN]).put("max", result[HeartRateRecord.BPM_MAX])
    }

    private fun stages(nights: List<Span>) = JSONArray(
        nights.filter { it.stages.isNotEmpty() }.map { night ->
            JSONObject().put("date", night.end.toLocalDate().toString()).put(
                "stages",
                JSONArray(night.stages.map { JSONObject().put("at", HealthDays.time(it.start)).put("stage", it.name).put("min", it.minutes.roundToInt()) }),
            )
        },
    )

    /** The newest first, up to [MAX_RECORDS]; whether that was all of them. */
    private suspend fun <T : Record> records(client: HealthConnectClient, type: KClass<T>, from: LocalDate, to: LocalDate, zone: ZoneId): Pair<List<T>, Boolean> {
        val range = TimeRangeFilter.between(from.atStartOfDay(zone).toInstant(), to.plusDays(1).atStartOfDay(zone).toInstant())
        val all = mutableListOf<T>()
        var page: String? = null
        do {
            val answer = client.readRecords(ReadRecordsRequest(type, range, ascendingOrder = false, pageSize = PAGE, pageToken = page))
            all += answer.records
            page = answer.pageToken
        } while (!page.isNullOrEmpty() && all.size < MAX_RECORDS)
        return all to page.isNullOrEmpty()
    }

    private suspend fun newest(client: HealthConnectClient, type: KClass<out Record>, origin: DataOrigin, from: LocalDate, to: LocalDate): Instant? {
        val range = TimeRangeFilter.between(from.atStartOfDay(), to.plusDays(1).atStartOfDay())
        return when (val record = client.readRecords(ReadRecordsRequest(type, range, setOf(origin), ascendingOrder = false, pageSize = 1)).records.firstOrNull()) {
            is StepsRecord -> record.endTime
            is DistanceRecord -> record.endTime
            is ActiveCaloriesBurnedRecord -> record.endTime
            is HeartRateRecord -> record.endTime
            else -> null
        }
    }

    /**
     * Who shares, from the last week's answer; and the apps on this phone that could: their Health Connect
     * permissions say whether the person has let them write yet.
     */
    override suspend fun look(context: Context): JSONObject {
        val today = LocalDate.now()
        val seen = reading { read(context, HealthAsk(PARTS.keys.toList(), today.minusDays(6), today, false)) }
        val apps = JSONArray(
            writers(context.packageManager).filter { it.packageName != context.packageName }.map { app ->
                JSONObject().put("package", app.packageName).put("app", label(context, app.packageName)).put("allowed", mayWrite(app))
                    .put("page", ownPage(context, app.packageName) != null)
            }.sortedBy { it.getString("app") },
        )
        return JSONObject().put("sources", seen.getJSONArray("sources")).put("missing", seen.getJSONArray("missing")).put("apps", apps)
    }

    /** Apps that ask to write to Health Connect; the manifest's queries make them visible. */
    private fun writers(packages: PackageManager): List<PackageInfo> =
        packages.getInstalledPackages(PackageManager.GET_PERMISSIONS).filter { app -> app.requestedPermissions.orEmpty().any { it.startsWith(WRITE) } }

    private fun mayWrite(app: PackageInfo): Boolean {
        val flags = app.requestedPermissionsFlags ?: return false
        return app.requestedPermissions.orEmpty().withIndex().any { (i, p) -> p.startsWith(WRITE) && flags[i] and PackageInfo.REQUESTED_PERMISSION_GRANTED != 0 }
    }

    /**
     * [page]: "permissions" is what Health Connect lets Mewla read, "share" is where [app] is let write, "data" is
     * Health Connect itself, "update" its page in the store.
     */
    override fun open(activity: ComponentActivity, page: String, app: String?) {
        val own = app?.takeIf { page == "share" }?.let { ownPage(activity, it) }
        val target = if (page == "share") app else activity.packageName
        val manage = Intent(MANAGE_PERMISSIONS).putExtra(Intent.EXTRA_PACKAGE_NAME, target).takeIf { Build.VERSION.SDK_INT >= 34 && target != null && page != "data" }
        val settings = Intent(HealthConnectClient.ACTION_HEALTH_CONNECT_SETTINGS)
        val store = Intent(Intent.ACTION_VIEW, Uri.parse("market://details?id=com.google.android.apps.healthdata&url=healthconnect%3A%2F%2Fonboarding"))
        val launcher = app?.takeIf { page == "share" }?.let { activity.packageManager.getLaunchIntentForPackage(it) }
        val ways = if (page == "update") listOf(store) else listOfNotNull(own, manage, settings, launcher)
        for (way in ways) {
            try {
                activity.startActivity(way)
                return
            } catch (_: ActivityNotFoundException) {
            } catch (_: SecurityException) {
            }
        }
        throw Refused(Refused.UNSUPPORTED, "This phone has no such page")
    }

    /**
     * Xiaomi's band apps share only once their own Health Connect page was opened: in China the app does not lead to
     * it, so Mewla does.
     */
    private fun ownPage(context: Context, app: String): Intent? {
        if (app !in XIAOMI) return null
        val page = Intent().setComponent(ComponentName(app, "com.xiaomi.fitness.access.health_connect.HealthConnectIntroductionActivity"))
        return page.takeIf { context.packageManager.resolveActivity(it, 0)?.activityInfo?.exported == true }
    }

    private fun client(context: Context): HealthConnectClient {
        if (HealthConnectClient.getSdkStatus(context) != HealthConnectClient.SDK_AVAILABLE) throw Refused(Refused.UNSUPPORTED)
        return HealthConnectClient.getOrCreate(context)
    }

    private fun offers(client: HealthConnectClient, feature: Int) = client.features.getFeatureStatus(feature) == HealthConnectFeatures.FEATURE_STATUS_AVAILABLE

    private suspend fun <T> reading(work: suspend () -> T): T = try {
        work()
    } catch (e: SecurityException) {
        throw Refused(Refused.TAKEN_BACK)
    } catch (e: RemoteException) {
        throw Refused(Refused.FAILED, "Health Connect did not answer")
    } catch (e: IOException) {
        throw Refused(Refused.FAILED, "Health Connect could not read its data")
    }

    /** An app's name as the person knows it; the phone's own step counter has none. */
    private fun label(context: Context, app: String): String {
        if (app == "android" || app.startsWith("com.android.healthconnect.phone")) return "This phone"
        return runCatching { context.packageManager.run { getApplicationLabel(getApplicationInfo(app, 0)).toString() } }.getOrDefault(app)
    }

    private fun night(r: SleepSessionRecord) = Span(
        r.metadata.dataOrigin.packageName, at(r.startTime, r.startZoneOffset), at(r.endTime, r.endZoneOffset),
        stages = r.stages.map { Stage(stage(it.stage), at(it.startTime, r.startZoneOffset), at(it.endTime, r.startZoneOffset)) },
    )

    private fun workout(r: ExerciseSessionRecord) =
        Span(r.metadata.dataOrigin.packageName, at(r.startTime, r.startZoneOffset), at(r.endTime, r.endZoneOffset), type = WORKOUTS[r.exerciseType] ?: "other")

    private fun at(time: Instant, offset: ZoneOffset?): ZonedDateTime = time.atZone(offset ?: ZoneId.systemDefault().rules.getOffset(time))

    private fun stage(stage: Int): String = when (stage) {
        SleepSessionRecord.STAGE_TYPE_DEEP -> "deep"
        SleepSessionRecord.STAGE_TYPE_LIGHT -> "light"
        SleepSessionRecord.STAGE_TYPE_REM -> "rem"
        SleepSessionRecord.STAGE_TYPE_SLEEPING -> "asleep"
        SleepSessionRecord.STAGE_TYPE_AWAKE, SleepSessionRecord.STAGE_TYPE_AWAKE_IN_BED, SleepSessionRecord.STAGE_TYPE_OUT_OF_BED -> "awake"
        else -> "unknown"
    }

    private companion object {
        val calls = AtomicInteger()
        const val PAGE = 2_000
        const val MAX_RECORDS = 20_000
        const val NO_SHEET_MS = 700L
        const val WRITE = "android.permission.health.WRITE_"
        /** android.health.connect.HealthConnectManager.ACTION_MANAGE_HEALTH_PERMISSIONS (Android 14). */
        const val MANAGE_PERMISSIONS = "android.health.connect.action.MANAGE_HEALTH_PERMISSIONS"
        val XIAOMI = setOf("com.mi.health", "com.xiaomi.wearable")
        val BACKGROUND = HealthPermission.PERMISSION_READ_HEALTH_DATA_IN_BACKGROUND
        val HISTORY = HealthPermission.PERMISSION_READ_HEALTH_DATA_HISTORY

        fun permission(type: KClass<out Record>) = HealthPermission.getReadPermission(type)

        val PARTS: Map<String, KClass<out Record>> = linkedMapOf(
            "steps" to StepsRecord::class,
            "distance" to DistanceRecord::class,
            "active_calories" to ActiveCaloriesBurnedRecord::class,
            "sleep" to SleepSessionRecord::class,
            "heart_rate" to HeartRateRecord::class,
            "oxygen" to OxygenSaturationRecord::class,
            "workouts" to ExerciseSessionRecord::class,
        )

        val WORKOUTS: Map<Int, String> = mapOf(
            ExerciseSessionRecord.EXERCISE_TYPE_BADMINTON to "badminton",
            ExerciseSessionRecord.EXERCISE_TYPE_BASKETBALL to "basketball",
            ExerciseSessionRecord.EXERCISE_TYPE_BIKING to "cycling",
            ExerciseSessionRecord.EXERCISE_TYPE_BIKING_STATIONARY to "indoor cycling",
            ExerciseSessionRecord.EXERCISE_TYPE_BOXING to "boxing",
            ExerciseSessionRecord.EXERCISE_TYPE_CALISTHENICS to "calisthenics",
            ExerciseSessionRecord.EXERCISE_TYPE_DANCING to "dancing",
            ExerciseSessionRecord.EXERCISE_TYPE_ELLIPTICAL to "elliptical",
            ExerciseSessionRecord.EXERCISE_TYPE_EXERCISE_CLASS to "class",
            ExerciseSessionRecord.EXERCISE_TYPE_FOOTBALL_AMERICAN to "american football",
            ExerciseSessionRecord.EXERCISE_TYPE_GOLF to "golf",
            ExerciseSessionRecord.EXERCISE_TYPE_HIGH_INTENSITY_INTERVAL_TRAINING to "interval training",
            ExerciseSessionRecord.EXERCISE_TYPE_HIKING to "hiking",
            ExerciseSessionRecord.EXERCISE_TYPE_MARTIAL_ARTS to "martial arts",
            ExerciseSessionRecord.EXERCISE_TYPE_PILATES to "pilates",
            ExerciseSessionRecord.EXERCISE_TYPE_ROCK_CLIMBING to "climbing",
            ExerciseSessionRecord.EXERCISE_TYPE_ROWING to "rowing",
            ExerciseSessionRecord.EXERCISE_TYPE_ROWING_MACHINE to "rowing machine",
            ExerciseSessionRecord.EXERCISE_TYPE_RUNNING to "running",
            ExerciseSessionRecord.EXERCISE_TYPE_RUNNING_TREADMILL to "treadmill",
            ExerciseSessionRecord.EXERCISE_TYPE_SKIING to "skiing",
            ExerciseSessionRecord.EXERCISE_TYPE_SNOWBOARDING to "snowboarding",
            ExerciseSessionRecord.EXERCISE_TYPE_SOCCER to "football",
            ExerciseSessionRecord.EXERCISE_TYPE_STAIR_CLIMBING to "stairs",
            ExerciseSessionRecord.EXERCISE_TYPE_STRENGTH_TRAINING to "strength",
            ExerciseSessionRecord.EXERCISE_TYPE_STRETCHING to "stretching",
            ExerciseSessionRecord.EXERCISE_TYPE_SWIMMING_OPEN_WATER to "open water swimming",
            ExerciseSessionRecord.EXERCISE_TYPE_SWIMMING_POOL to "swimming",
            ExerciseSessionRecord.EXERCISE_TYPE_TABLE_TENNIS to "table tennis",
            ExerciseSessionRecord.EXERCISE_TYPE_TENNIS to "tennis",
            ExerciseSessionRecord.EXERCISE_TYPE_VOLLEYBALL to "volleyball",
            ExerciseSessionRecord.EXERCISE_TYPE_WALKING to "walking",
            ExerciseSessionRecord.EXERCISE_TYPE_WEIGHTLIFTING to "weights",
            ExerciseSessionRecord.EXERCISE_TYPE_YOGA to "yoga",
        )
    }
}
