# Copyright The Kubeflow Authors.
#
# Licensed under the Apache License, Version 2.0 (the "License");
# you may not use this file except in compliance with the License.
# You may obtain a copy of the License at
#
#     http://www.apache.org/licenses/LICENSE-2.0
#
# Unless required by applicable law or agreed to in writing, software
# distributed under the License is distributed on an "AS IS" BASIS,
# WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
# See the License for the specific language governing permissions and
# limitations under the License.

#!/bin/sh

# Fail closed: a setup step that fails has to stop the init container, because the
# application container reads this shared view. Only the failures this script can
# tolerate are handled explicitly.
set -eu

fluxroot=%s
mainHost=%s

# We need to "install" config assets separately. We may not have write to /opt/view.
installRoot=/mnt/flux/config
echo "Hello I am hostname $(hostname) running setup."

# Always use verbose, no reason to not here
echo "Flux install root: ${fluxroot}"
export fluxroot

# Add flux to the path (if using view)
export PATH=/opt/view/bin:$PATH

# If the view doesn't exist, ensure basic paths do
mkdir -p $fluxroot/bin

# Cron directory
mkdir -p $installRoot/etc/flux/system/cron.d
mkdir -p $installRoot/var/lib/flux

# These actions need to happen on all hosts
mkdir -p $installRoot/etc/flux/system
hosts="%s"

# Echo hosts here in case the main container needs to generate
echo "${hosts}" > ${installRoot}/etc/flux/system/hostlist

# Write the broker configuration. The file is replaced rather than appended to, so an
# init container that is retried in the same Pod leaves one valid document behind
# instead of a second copy of every table.
mkdir -p ${installRoot}/etc/flux/config
cat <<EOT > ${installRoot}/etc/flux/config/broker.toml
%s
EOT

echo
echo "🐸 Broker Configuration"
cat ${installRoot}/etc/flux/config/broker.toml

# The rundir needs to be created first, and owned by user flux
# Along with the state directory and curve certificate
mkdir -p ${installRoot}/run/flux ${installRoot}/etc/curve

viewroot=/mnt/flux
mkdir -p $viewroot/view

# Now prepare to copy finished spack view over
echo "Moving content from /opt/view to be in shared volume at $viewroot"
# Note that /opt/view is a symlink to here. The view directory is quoted and
# checked: an image without one used to leave the copy below matching nothing.
view="/opt/views/._view/$(ls /opt/views/._view/ | head -n 1)"
if [ ! -d "${view}" ]; then
    echo "no view found under /opt/views/._view" >&2
    exit 1
fi

# We have to move both of these paths - spack makes link to /opt/software
# /opt/software will need to be restored in application container. An image
# without software is tolerated by copying nothing, so the application container
# still finds an empty directory rather than a missing one.
cp -R "${view}"/* $viewroot/view
mkdir -p $viewroot/software
if [ -d /opt/software ]; then
    cp -R /opt/software/. $viewroot/software/
fi

# This is a marker to indicate the copy is done. It is written only after every
# copy above succeeded, so the operator cannot read it over an incomplete view.
touch $viewroot/flux-operator-done.txt
echo "Application is done."
