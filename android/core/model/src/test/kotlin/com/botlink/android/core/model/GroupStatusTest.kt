package com.botlink.android.core.model

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

class GroupStatusTest {
    @Test
    fun `wire values match the admin API`() {
        assertEquals("waiting_for_leader", GroupStatus.WaitingForLeader.wire)
        assertEquals("running", GroupStatus.Running.wire)
        assertEquals("paused", GroupStatus.Paused.wire)
        assertEquals("completed", GroupStatus.Completed.wire)
        assertEquals("stopped", GroupStatus.Stopped.wire)
    }

    @Test
    fun `every wire value round-trips`() {
        GroupStatus.entries.forEach { status ->
            assertEquals(status, GroupStatus.fromWire(status.wire))
        }
    }

    @Test
    fun `an unknown status maps to null instead of guessing`() {
        assertNull(GroupStatus.fromWire("archived"))
    }

    @Test
    fun `turn mode wire values round-trip`() {
        TurnMode.entries.forEach { mode ->
            assertEquals(mode, TurnMode.fromWire(mode.wire))
        }
    }

    @Test
    fun `a completed session clamps the turn counter to max turns`() {
        val summary =
            GroupSummary(
                id = "g1",
                name = "Group",
                status = GroupStatus.Completed,
                turnMode = TurnMode.AutoRoundRobin,
                turnSeq = 7,
                maxTurns = 6,
                memberCount = 3,
                onlineCount = 1
            )

        assertEquals(6, summary.displayedTurn)
    }

    @Test
    fun `the turn counter never goes below zero`() {
        val summary =
            GroupSummary(
                id = "g1",
                name = "Group",
                status = GroupStatus.Running,
                turnMode = TurnMode.LeaderRound,
                turnSeq = -2,
                maxTurns = 6,
                memberCount = 3,
                onlineCount = 3
            )

        assertEquals(0, summary.displayedTurn)
    }
}
