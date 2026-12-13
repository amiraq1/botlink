package com.botlink.android.core.database

import androidx.room.Room
import androidx.test.core.app.ApplicationProvider
import com.botlink.android.core.model.GroupStatus
import com.botlink.android.core.model.GroupSummary
import com.botlink.android.core.model.TurnMode
import kotlinx.coroutines.runBlocking
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner

@RunWith(RobolectricTestRunner::class)
class GroupSummaryDaoTest {
    private val db =
        Room.inMemoryDatabaseBuilder(
            ApplicationProvider.getApplicationContext(),
            BotlinkDatabase::class.java
        ).allowMainThreadQueries().build()
    private val dao = db.groupSummaryDao()

    @After
    fun tearDown() {
        db.close()
    }

    private fun entity(id: String, updated: Long) = GroupSummary(
        id = id,
        name = "Group $id",
        status = GroupStatus.Running,
        turnMode = TurnMode.AutoRoundRobin,
        turnSeq = 1,
        maxTurns = 6,
        memberCount = 2,
        onlineCount = 1,
        lastActivityEpochMillis = updated
    ).toEntity()

    @Test
    fun `rows are ordered by updatedAt descending`() = runBlocking {
        dao.replaceAll(listOf(entity("a", 10L), entity("b", 30L), entity("c", 20L)))
        val ids = dao.getAll().map { it.id }
        assertEquals(listOf("b", "c", "a"), ids)
    }

    @Test
    fun `replaceAll with an empty list clears the table`() = runBlocking {
        dao.replaceAll(listOf(entity("a", 10L)))
        dao.replaceAll(emptyList())
        assertTrue(dao.getAll().isEmpty())
    }

    @Test
    fun `replaceAll replaces previous rows`() = runBlocking {
        dao.replaceAll(listOf(entity("a", 10L), entity("b", 20L)))
        dao.replaceAll(listOf(entity("c", 30L)))
        assertEquals(listOf("c"), dao.getAll().map { it.id })
    }

    @Test
    fun `clearAll empties the table`() = runBlocking {
        dao.replaceAll(listOf(entity("a", 10L)))
        db.clearAll()
        assertTrue(dao.getAll().isEmpty())
    }

    @Test
    fun `a thousand rows survive a replaceAll`() = runBlocking {
        val rows = (1..1000).map { entity("g$it", it.toLong()) }
        dao.replaceAll(rows)
        assertEquals(1000, dao.getAll().size)
    }
}
