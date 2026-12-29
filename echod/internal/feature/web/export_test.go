package web

// AddonUIDs is the range addonGate turns away, for the test that holds it against feature/addons'.
func AddonUIDs() (first, last uint32) { return addonUIDFirst, addonUIDLast }
