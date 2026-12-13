package com.botlink.android.core.database

import android.content.Context
import androidx.room.Database
import androidx.room.Room
import androidx.room.RoomDatabase
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext

@Database(
    entities = [GroupSummaryEntity::class],
    version = 1,
    exportSchema = true
)
abstract class BotlinkDatabase : RoomDatabase() {
    abstract fun groupSummaryDao(): GroupSummaryDao

    suspend fun clearAll() = withContext(Dispatchers.IO) {
        clearAllTables()
    }

    companion object {
        const val NAME = "botlink.db"

        fun create(context: Context): BotlinkDatabase = Room.databaseBuilder(
            context.applicationContext,
            BotlinkDatabase::class.java,
            NAME
        ).build()
    }
}
