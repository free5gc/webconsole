package mongodb

import (
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
)

// TestReplaceSessionQuotaRetriesOnDebit: CHF debits the balance between
// webconsole's read and its update.
func TestReplaceSessionQuotaRetriesOnDebit(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	matched := func(n int) bson.D {
		return mtest.CreateSuccessResponse(bson.E{Key: "n", Value: n}, bson.E{Key: "nModified", Value: n})
	}
	id := primitive.NewObjectID()

	mt.Run("debited", func(mt *mtest.T) {
		mt.AddMockResponses(
			matched(0),
			mtest.CreateCursorResponse(0, mt.DB.Name()+"."+mt.Coll.Name(), mtest.FirstBatch,
				bson.D{{Key: "_id", Value: id}, {Key: fieldQuota, Value: "30"}}),
			matched(1),
		)
		require.NoError(mt, replaceSessionQuota(t.Context(), mt.Coll, id, "40", "1000"))

		var compared []string
		for _, event := range mt.GetAllStartedEvents() {
			if event.CommandName != "update" {
				continue
			}
			updates, err := event.Command.Lookup("updates").Array().Values()
			require.NoError(mt, err)
			update := updates[0].Document()
			require.Equal(mt, id, update.Lookup("q", "_id").ObjectID())
			require.Equal(mt, "1000", update.Lookup("u", "$set", fieldQuota).StringValue())
			compared = append(compared, update.Lookup("q", fieldQuota).StringValue())
		}
		require.Equal(mt, []string{"40", "30"}, compared, "each update compares the balance last read")
	})
	mt.Run("released", func(mt *mtest.T) {
		mt.AddMockResponses(
			matched(0),
			mtest.CreateCursorResponse(0, mt.DB.Name()+"."+mt.Coll.Name(), mtest.FirstBatch),
		)
		require.ErrorIs(mt, replaceSessionQuota(t.Context(), mt.Coll, id, "40", "1000"), mongo.ErrNoDocuments)
	})
}
