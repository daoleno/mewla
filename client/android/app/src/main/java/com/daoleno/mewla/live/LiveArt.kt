package com.daoleno.mewla.live

import android.content.Context
import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.graphics.Canvas
import android.graphics.Paint
import android.graphics.RectF
import androidx.core.content.ContextCompat
import com.daoleno.mewla.R
import kotlin.math.PI
import kotlin.math.max
import kotlin.math.roundToInt

/**
 * The live surfaces' row mark: the app's progress ring (client ui/kit/ProgressHalo.tsx: the track circle, from
 * twelve o'clock an arc as far as the Work has come, closed but for a small gap in the last stretch; never a
 * number) in one colour, the bare track for a row with no measure, or the red dot when it waits for you. No
 * agent logo: nearly every row is the same agent, so it told nothing apart (owner 2026-12-03). RemoteViews
 * can only show bitmaps, so it is drawn here.
 */
internal object LiveArt {
  /** [item]'s mark in a [sizeDp] square. */
  fun mark(context: Context, item: LiveItem, sizeDp: Float): Bitmap {
    val density = context.resources.displayMetrics.density
    val size = (sizeDp * density).roundToInt().coerceAtLeast(1)
    val bitmap = Bitmap.createBitmap(size, size, Bitmap.Config.ARGB_8888)
    val canvas = Canvas(bitmap)
    if (item.asks) {
      val paint = Paint(Paint.ANTI_ALIAS_FLAG).apply { color = ContextCompat.getColor(context, R.color.mewla_seal) }
      canvas.drawCircle(size / 2f, size / 2f, size * 0.3f, paint)
      return bitmap
    }
    val stroke = max(2f * density, size * 0.14f)
    drawRing(context, canvas, size.toFloat(), stroke, item.ring)
    return bitmap
  }

  /** The cat the app's header shows: attentive when something waits for you, else at work. */
  fun cat(context: Context, needs: Boolean): Bitmap =
    BitmapFactory.decodeResource(context.resources, if (needs) R.drawable.mewla_pet_attention else R.drawable.mewla_pet_working)

  private fun drawRing(context: Context, canvas: Canvas, size: Float, stroke: Float, ring: LiveRing?) {
    val paint = Paint(Paint.ANTI_ALIAS_FLAG).apply {
      style = Paint.Style.STROKE
      strokeWidth = stroke
      color = ContextCompat.getColor(context, R.color.mewla_track)
    }
    val half = stroke / 2f
    val oval = RectF(half, half, size - half, size - half)
    canvas.drawArc(oval, 0f, 360f, false, paint)
    if (ring == null) return
    val r = (size - stroke) / 2f
    val sweep = sweepDegrees(ring, stroke, r)
    if (sweep <= 0f) return
    paint.color = ContextCompat.getColor(context, R.color.mewla_meter)
    paint.strokeCap = Paint.Cap.ROUND
    canvas.drawArc(oval, -90f, sweep, false, paint)
  }

  /** The arc's sweep: as far as the value, or the whole circle less a gap of 1.6 strokes in the last stretch. */
  fun sweepDegrees(ring: LiveRing, stroke: Float, radius: Float): Float =
    if (ring.last) 360f - (stroke * 1.6f / radius) * (180f / PI.toFloat()) else 360f * ring.fraction
}
