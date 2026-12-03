// SPDX-FileCopyrightText: 2026 coRAN LABS Private Limited
// SPDX-FileCopyrightText: 2026 TOSSI Foundation
// SPDX-License-Identifier: Apache-2.0

package factory

import "testing"

func TestNFServicesLeaveOutSensing(t *testing.T) {
	c := &Config{Info: &Info{Version: "1.0.1"}, Configuration: &Configuration{
		Sbi: &Sbi{Scheme: "http", RegisterIPv4: "127.0.0.5", BindingIPv4: "127.0.0.5", Port: 8000},
		ServiceList: []Service{
			{ServiceName: ServiceTraffInflu},
			{ServiceName: ServiceSensing},
			{ServiceName: ServiceBdt},
		},
	}}
	got := c.NFServices()
	if len(got) != 2 || string(got[0].ServiceName) != ServiceTraffInflu || string(got[1].ServiceName) != ServiceBdt {
		t.Fatalf("NFServices %+v", got)
	}
	if got[0].ServiceInstanceId == got[1].ServiceInstanceId {
		t.Fatal("service instance ids not unique")
	}
}
