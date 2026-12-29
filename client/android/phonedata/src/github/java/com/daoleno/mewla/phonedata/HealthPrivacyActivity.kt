package com.daoleno.mewla.phonedata

import android.app.Activity
import android.content.Intent
import android.net.Uri
import android.os.Bundle

/** Health Connect's "privacy policy" link for Mewla: the page that says what happens to health data. */
class HealthPrivacyActivity : Activity() {
    override fun onCreate(state: Bundle?) {
        super.onCreate(state)
        runCatching { startActivity(Intent(Intent.ACTION_VIEW, Uri.parse(PAGE))) }
        finish()
    }

    private companion object {
        const val PAGE = "https://mewla.ai/privacy/#phone-data"
    }
}
