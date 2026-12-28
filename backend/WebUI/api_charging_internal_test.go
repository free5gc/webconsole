package WebUI

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/free5gc/chf/cdr/asn"
	"github.com/free5gc/chf/cdr/cdrFile"
	"github.com/free5gc/chf/cdr/cdrType"
)

// The CHF writes the CDRs of all charging sessions of a subscriber to one file. The usage of a session does
// not count any more when a later one has its PDU session ID or one of its rating groups.
func TestParseCDRFileSkipsEndedSessions(t *testing.T) {
	record := func(session string, pduSession, ratingGroup, volume int64) cdrFile.CDR {
		body, err := asn.BerMarshalWithParams(&cdrType.CHFRecord{
			Present: 1,
			ChargingFunctionRecord: &cdrType.ChargingRecord{
				ListOfMultipleUnitUsage: []cdrType.MultipleUnitUsage{{
					RatingGroup: cdrType.RatingGroupId{Value: ratingGroup},
					UsedUnitContainers: []cdrType.UsedUnitContainer{{
						DataTotalVolume:    &cdrType.DataVolumeOctets{Value: volume},
						DataVolumeUplink:   &cdrType.DataVolumeOctets{Value: volume},
						DataVolumeDownlink: &cdrType.DataVolumeOctets{},
					}},
				}},
				PDUSessionChargingInformation: &cdrType.PDUSessionChargingInformation{
					PDUSessionId: cdrType.PDUSessionId{Value: pduSession},
					NetworkSliceInstanceID: &cdrType.SingleNSSAI{
						SST: cdrType.SliceServiceType{Value: 1}, SD: &cdrType.SliceDifferentiator{Value: []byte("010203")},
					},
					DataNetworkNameIdentifier: &cdrType.DataNetworkNameIdentifier{Value: "internet"},
				},
				ChargingSessionIdentifier: &cdrType.ChargingSessionIdentifier{Value: asn.OctetString(session)},
			},
		}, "explicit,choice")
		require.NoError(t, err)
		return cdrFile.CDR{Hdr: cdrFile.CdrHeader{
			CdrLength: uint16(len(body)), DataRecordFormat: cdrFile.BasicEncodingRules,
		}, CdrByte: body}
	}
	records := []cdrFile.CDR{
		record("same PDU session", 1, 5, 1000), record("same PDU session", 1, 6, 800),
		record("same rating group", 2, 1, 500), record("same rating group", 2, 2, 300),
		record("new", 1, 1, 30), record("parallel", 3, 3, 7), record("new", 1, 1, 4),
	}
	name := filepath.Join(t.TempDir(), "subscriber.cdr")
	require.NoError(t, cdrFile.CDRFile{
		Hdr:     cdrFile.CdrFileHeader{FileLength: 0xffffffff, HeaderLength: 54, NumberOfCdrsInFile: uint32(len(records))},
		CdrList: records,
	}.Encoding(name))

	usage := parseCDRFile(name)
	require.Len(t, usage, 2)
	require.Equal(t, int64(34), usage[1].TotalVol)
	require.Equal(t, int64(34), usage[1].UlVol)
	require.Equal(t, int64(7), usage[3].TotalVol)
	require.Equal(t, "internet", usage[1].Dnn)
	require.Equal(t, "01010203", usage[1].Snssai)
}
