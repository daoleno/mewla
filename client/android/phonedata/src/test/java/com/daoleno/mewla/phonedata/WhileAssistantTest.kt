package com.daoleno.mewla.phonedata

import android.content.Context
import android.content.ContextWrapper
import androidx.activity.ComponentActivity
import kotlinx.coroutines.runBlocking
import org.json.JSONObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

class WhileAssistantTest {
    private var held = false
    private var read = 0
    private var state = "ready"
    private val sms = object : DataKind {
        override val name = "sms"
        /** The person allowed it in a question of its own: Android leaves that when another app becomes the assistant. */
        override suspend fun access(context: Context) = Access(state, listOf("messages"), background = true)
        override suspend fun ask(activity: ComponentActivity) = Unit
        override suspend fun giveBack(context: Context) = Unit
        override suspend fun answer(context: Context, args: JSONObject, screen: ComponentActivity?): JSONObject = JSONObject().put("read", ++read)
        override suspend fun look(context: Context) = JSONObject()
        override fun open(activity: ComponentActivity, page: String, app: String?) = Unit
    }
    private val kind = WhileAssistant(sms) { held }
    private val context = ContextWrapper(null)

    @Test
    fun itIsReadOnlyWhileMewlaIsTheAssistantWhateverAndroidStillAllows() = runBlocking {
        assertEquals(Access.ASSISTANT, kind.access(context).state)
        assertEquals(Refused.NOT_CONNECTED, runCatching { kind.answer(context, JSONObject(), null) }.exceptionOrNull().let { (it as Refused).code })
        assertEquals(0, read)
        held = true
        assertEquals("ready", kind.access(context).state)
        assertEquals(1, kind.answer(context, JSONObject(), null).getInt("read"))
        held = false
        assertTrue(runCatching { kind.answer(context, JSONObject(), null) }.isFailure)
        assertEquals(1, read)
    }

    @Test
    fun whatAndroidStillAllowsIsSaidSoThatItIsGivenBack() = runBlocking {
        assertEquals(listOf("messages"), kind.access(context).allowed)
    }

    @Test
    fun aPhoneWithoutSmsDoesNotSendThePersonToTheAssistantPage() = runBlocking {
        state = "unsupported"
        assertEquals("unsupported", kind.access(context).state)
    }
}
