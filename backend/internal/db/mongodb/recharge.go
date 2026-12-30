package mongodb

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"

	"github.com/free5gc/util/mongoapi"
	"github.com/free5gc/webconsole/backend/internal/db"
)

const (
	rechargeTimeout     = 5 * time.Second
	rechargeCASAttempts = 8
)

// rechargeSessions applies online quota changes to the sessions already
// charged from the changed templates. PCF copies the template into a
// per-session record (with a ratingGroup) that CHF's ABMF debits; changing only
// the template would leave active sessions on the old balance. One RechargeEvent
// is returned per session whose balance was replaced.
func (m *webconsoleMongo) rechargeSessions(
	ctx context.Context, k db.SubscriberKey, changes []db.QuotaChange, ec *errorCollector,
) []db.RechargeEvent {
	if len(changes) == 0 {
		return nil
	}
	// The templates are stored: finish even if the client disconnects.
	ctx = context.WithoutCancel(ctx)
	coll := mongoapi.Client.Database(m.dbName).Collection(collChargingData)
	var events []db.RechargeEvent
	for _, change := range changes {
		sessions, err := findChargedSessions(ctx, coll, sessionFilter(k, change))
		if err != nil {
			ec.add(fmt.Errorf("find charged sessions of UE %s: %w", k.UeId, err))
			continue
		}
		for _, session := range sessions {
			ratingGroup, ok := session[fieldRatingGroup].(int32)
			if !ok {
				continue
			}
			err = replaceSessionQuota(ctx, coll, session["_id"], session[fieldQuota], change.Quota)
			if errors.Is(err, mongo.ErrNoDocuments) {
				// The session was released in the meantime: nothing to recharge.
				continue
			}
			if err != nil {
				ec.add(fmt.Errorf("recharge UE %s rating group %d: %w", k.UeId, ratingGroup, err))
				continue
			}
			events = append(events, db.RechargeEvent{UeId: k.UeId, RatingGroup: ratingGroup})
		}
	}
	return events
}

func sessionFilter(k db.SubscriberKey, change db.QuotaChange) bson.M {
	filter := keyFilter(k)
	filter[fieldSnssai] = change.Snssai
	filter[fieldDnn] = change.Dnn
	filter[fieldFilter] = change.Filter
	filter[fieldRatingGroup] = bson.M{"$ne": nil}
	// Session copies keep the qosRef of the template they were made from,
	// which may differ from the renumbered one; match flows without it.
	if change.Filter == "" {
		filter[fieldQosRef] = qosRefCondition(change.QosRef)
	}
	return filter
}

// findChargedSessions returns session charging records including their _id,
// which RestfulAPIGetMany strips.
func findChargedSessions(ctx context.Context, coll *mongo.Collection, filter bson.M) ([]bson.M, error) {
	ctx, cancel := context.WithTimeout(ctx, rechargeTimeout)
	defer cancel()
	cur, err := coll.Find(ctx, filter)
	if err != nil {
		return nil, err
	}
	var sessions []bson.M
	if err = cur.All(ctx, &sessions); err != nil {
		return nil, err
	}
	return sessions, nil
}

// replaceSessionQuota sets the balance with compare-and-swap on the previous
// value, so a debit CHF is writing at the same time is retried by CHF rather
// than silently lost, and a released session is never recreated
// (mongo.ErrNoDocuments).
func replaceSessionQuota(ctx context.Context, coll *mongo.Collection, id, current interface{}, quota string) error {
	ctx, cancel := context.WithTimeout(ctx, rechargeTimeout)
	defer cancel()
	for range rechargeCASAttempts {
		result, err := coll.UpdateOne(ctx, bson.M{"_id": id, fieldQuota: current},
			bson.M{"$set": bson.M{fieldQuota: quota}})
		if err != nil {
			return err
		}
		if result.MatchedCount == 1 {
			return nil
		}
		var latest bson.M
		if err = coll.FindOne(ctx, bson.M{"_id": id}).Decode(&latest); err != nil {
			return err
		}
		current = latest[fieldQuota]
	}
	return errors.New("session balance changed too often")
}
