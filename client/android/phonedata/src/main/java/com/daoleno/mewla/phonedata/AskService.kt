package com.daoleno.mewla.phonedata

import android.app.Service
import android.content.Context
import android.content.Intent
import android.os.IBinder
import android.os.PowerManager
import android.util.Log
import kotlin.concurrent.thread

/**
 * Keeps the app awake for the seconds a question from the computer takes with Mewla closed. Firebase hands over one
 * push at a time: answering there would hold back a calendar alert that comes meanwhile.
 */
class AskService : Service() {
    override fun onBind(intent: Intent?): IBinder? = null

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        val awake = getSystemService(PowerManager::class.java).newWakeLock(PowerManager.PARTIAL_WAKE_LOCK, "mewla:phone-data")
        awake.acquire(PhoneData.ASK_MS + 2_000)
        thread(name = "mewla-phone-ask") {
            try {
                PhoneData.answerAsk()
            } finally {
                if (awake.isHeld) awake.release()
                stopSelf(startId)
            }
        }
        return START_NOT_STICKY
    }

    companion object {
        /** From a push. A push the system gave no right to start anything is answered on a thread of its own, as long as that lasts. */
        fun start(context: Context) {
            PhoneData.init(context)
            try {
                context.startService(Intent(context, AskService::class.java))
            } catch (e: IllegalStateException) {
                Log.i("MewlaPhoneData", "asked by a push that may start nothing")
                thread(name = "mewla-phone-ask") { PhoneData.answerAsk() }
            }
        }
    }
}
